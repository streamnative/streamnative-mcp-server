// Copyright 2026 StreamNative
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package mcp

import (
	"context"
	"fmt"
	"github.com/streamnative/streamnative-mcp-server/pkg/auth"

	"github.com/streamnative/streamnative-mcp-server/pkg/common"
	"github.com/streamnative/streamnative-mcp-server/pkg/config"
	"github.com/streamnative/streamnative-mcp-server/pkg/kafka"
	context2 "github.com/streamnative/streamnative-mcp-server/pkg/mcp/internal/context"
	"github.com/streamnative/streamnative-mcp-server/pkg/pulsar"
	sncloud "github.com/streamnative/streamnative-mcp-server/sdk/sdk-apiserver"
)

// DefaultKafkaPort is the default Kafka port for StreamNative Cloud.
const DefaultKafkaPort = 9093

// SetContext resolves and stores StreamNative Cloud context in memory.
func SetContext(ctx context.Context, options *config.Options, instanceName, clusterName string) error {
	snConfig := options.LoadConfigOrDie()
	myselfGrant, err := options.LoadGrant(snConfig.Auth.Audience)
	if err != nil || myselfGrant == nil {
		return fmt.Errorf("failed to auth to StreamNative Cloud: %v", err)
	}

	// Get API client from session
	session := context2.GetSNCloudSession(ctx)
	if session == nil {
		return fmt.Errorf("failed to get StreamNative Cloud session")
	}

	apiClient, err := session.GetAPIClient()
	if err != nil {
		return fmt.Errorf("failed to get API client: %v", err)
	}

	issuer := snConfig.Auth.Issuer()
	gateway := ""
	if instanceName == options.PulsarInstance && clusterName == options.PulsarCluster {
		issuer.Audience = options.ClusterAudience
		gateway = options.Gateway
	} else {
		issuer.Audience = ""
	}
	if issuer.Audience == "" {
		legacyIssuer, err := legacyClusterIssuer(ctx, apiClient, options.Organization, instanceName, issuer)
		if err != nil {
			return err
		}
		issuer = *legacyIssuer
	}

	clusters, clustersBody, err := apiClient.CloudStreamnativeIoV1alpha1Api.ListCloudStreamnativeIoV1alpha1NamespacedPulsarCluster(ctx, options.Organization).Execute()
	if err != nil {
		return fmt.Errorf("failed to list pulsar clusters: %v", err)
	}
	defer func() { _ = clustersBody.Body.Close() }()
	var cluster sncloud.ComGithubStreamnativeCloudApiServerPkgApisCloudV1alpha1PulsarCluster
	foundCluster := false
	for _, c := range clusters.Items {
		if *c.Metadata.Name == clusterName && c.Spec.InstanceName == instanceName {
			if common.IsClusterAvailable(c) {
				cluster = c
				foundCluster = true
				break
			}
			return fmt.Errorf("pulsar cluster %s is not available", clusterName)
		}
	}
	if !foundCluster {
		return fmt.Errorf("pulsar cluster %s not found", clusterName)
	}

	dnsName, err := clusterServiceDNS(cluster, gateway)
	if err != nil {
		return err
	}

	tokenKey := fmt.Sprintf("cluster:%q:%q", issuer.IssuerEndpoint, issuer.Audience)

	accessToken := ""
	refreshToken := true
	cachedGrant, err := options.LoadGrant(tokenKey)
	if err == nil && cachedGrant != nil {

		cacheHasValidToken, err := common.HasCachedValidToken(cachedGrant)
		if err != nil {
			cacheHasValidToken = false
		}

		if cacheHasValidToken {
			tokenAboutToExpire, err := common.IsTokenAboutToExpire(cachedGrant, common.TokenRefreshWindow)
			if err != nil {
				tokenAboutToExpire = true
			}

			if !tokenAboutToExpire {
				refreshToken = false
				accessToken = cachedGrant.Token.AccessToken
			}
		}
	}

	if refreshToken {
		flow, err := getFlow(&issuer, myselfGrant)
		if err != nil {
			return fmt.Errorf("failed to get flow: %v", err)
		}

		newGrant, err := flow.Authorize()
		if err != nil {
			return fmt.Errorf("failed to authorize: %v", err)
		}

		if newGrant.Token != nil {
			_ = options.SaveGrant(tokenKey, *newGrant)
			accessToken = newGrant.Token.AccessToken
		}
	}

	if accessToken == "" {
		return fmt.Errorf("failed to get access token")
	}

	psession := context2.GetPulsarSession(ctx)
	if psession == nil {
		return fmt.Errorf("failed to get pulsar session")
	}
	err = psession.SetPulsarContext(pulsar.PulsarContext{
		WebServiceURL: getWebServiceURL(dnsName),
		ServiceURL:    getServiceURL(dnsName),
		Token:         accessToken,
	})
	if err != nil {
		return fmt.Errorf("failed to change pulsar context: %v", err)
	}

	kctx := kafka.KafkaContext{
		BootstrapServers:       fmt.Sprintf("%s:%d", dnsName, DefaultKafkaPort),
		SchemaRegistryURL:      fmt.Sprintf("https://%s/kafka", dnsName),
		ConnectURL:             getKafkaConnectURL(dnsName),
		AuthType:               "sasl_ssl",
		AuthMechanism:          "PLAIN",
		AuthUser:               "public/default",
		AuthPass:               "token:" + accessToken,
		UseTLS:                 true,
		SchemaRegistryAuthUser: "public/default",
		SchemaRegistryAuthPass: accessToken,
		ConnectAuthUser:        "public/default",
		ConnectAuthPass:        accessToken,
	}

	ksession := context2.GetKafkaSession(ctx)
	if ksession == nil {
		return fmt.Errorf("failed to get kafka session")
	}
	err = ksession.SetKafkaContext(kctx)
	if err != nil {
		return fmt.Errorf("failed to change kafka context: %v", err)
	}

	session.SetPulsarClusterContext(instanceName, clusterName)

	// TODO: check if need to set log client
	// if issuer != nil && options.AuthOptions.Store != nil {
	// }

	return nil
}

func clusterServiceDNS(cluster sncloud.ComGithubStreamnativeCloudApiServerPkgApisCloudV1alpha1PulsarCluster, gateway string) (string, error) {
	for _, endpoint := range cluster.Spec.ServiceEndpoints {
		if endpoint.GetType() == "service" && endpoint.DnsName != "" && (gateway == "" || endpoint.GetGateway() == gateway) {
			return endpoint.DnsName, nil
		}
	}
	return "", fmt.Errorf("no service endpoint for cluster %q with gateway %q", cluster.Metadata.GetName(), gateway)
}

func legacyClusterIssuer(ctx context.Context, apiClient *sncloud.APIClient, org, instanceName string, issuer auth.Issuer) (*auth.Issuer, error) {
	instances, instancesBody, err := apiClient.CloudStreamnativeIoV1alpha1Api.ListCloudStreamnativeIoV1alpha1NamespacedPulsarInstance(ctx, org).Execute()
	if err != nil {
		return nil, fmt.Errorf("failed to list pulsar instances: %v", err)
	}
	defer func() { _ = instancesBody.Body.Close() }()

	for _, instance := range instances.Items {
		if instance.Metadata.GetName() == instanceName {
			return getIssuer(&instance, issuer)
		}
	}
	return nil, fmt.Errorf("pulsar instance %s not found in organization %s", instanceName, org)
}

// ResetContext clears StreamNative Cloud cluster bindings and protocol sessions.
func ResetContext(ctx context.Context) error {
	session := context2.GetSNCloudSession(ctx)
	if session == nil {
		return fmt.Errorf("failed to get StreamNative Cloud session")
	}

	psession := context2.GetPulsarSession(ctx)
	if psession == nil {
		return fmt.Errorf("failed to get pulsar session")
	}

	ksession := context2.GetKafkaSession(ctx)
	if ksession == nil {
		return fmt.Errorf("failed to get kafka session")
	}

	psession.ResetPulsarContext()
	ksession.ResetKafkaContext()
	session.ResetPulsarClusterContext()

	return nil
}
