// Copyright 2026 StreamNative
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/99designs/keyring"
	"github.com/streamnative/streamnative-mcp-server/pkg/auth"
	"github.com/streamnative/streamnative-mcp-server/pkg/auth/store"
	"github.com/streamnative/streamnative-mcp-server/pkg/config"
	"github.com/streamnative/streamnative-mcp-server/pkg/kafka"
	"github.com/streamnative/streamnative-mcp-server/pkg/pulsar"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func TestStartupWithResolvedInstanceAndSelectedGateway(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/pulsarclusters") {
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"items":[{"metadata":{"name":"cluster"},"spec":{"instanceName":"instance","serviceEndpoints":[{"type":"service","gateway":"public","dnsName":"public.example"},{"type":"service","gateway":"private","dnsName":"private.example"}]},"status":{"broker":{"readyReplicas":1},"conditions":[{"type":"Ready","status":"True"}]}}]}`)
	}))
	defer api.Close()
	s, err := config.NewSNCloudSession(config.SNCloudContext{APIURL: api.URL, JWTToken: "control"})
	require.NoError(t, err)
	p, k := &pulsar.Session{}, &kafka.Session{}
	ctx := WithKafkaSession(WithPulsarSession(WithSNCloudSession(context.Background(), s), p), k)
	shared, err := store.NewKeyringStore(keyring.NewArrayKeyring(nil))
	require.NoError(t, err)
	o := config.NewConfigOptions()
	o.Audience, o.IssuerEndpoint = "control", "https://issuer.example"
	o.Organization, o.PulsarInstance, o.PulsarCluster, o.ClusterAudience, o.Gateway = "org", "instance", "cluster", "urn:sn:cloud:org", "private"
	clusterTokenKey := fmt.Sprintf("cluster:%q:%q", o.IssuerEndpoint, o.ClusterAudience)
	for _, clientID := range []string{"first", "second"} {
		o.Store = store.ForServiceAccount(shared, o.IssuerEndpoint, clientID)
		for _, key := range []string{o.Audience, clusterTokenKey} {
			_, err = o.LoadGrant(key)
			require.ErrorIs(t, err, store.ErrNoAuthenticationData)
			err = o.SaveGrant(key, auth.AuthorizationGrant{Type: auth.GrantTypeClientCredentials, ClientCredentials: &auth.KeyFile{ClientID: clientID}, Token: &oauth2.Token{AccessToken: clientID, Expiry: time.Now().Add(time.Hour)}})
			require.NoError(t, err)
		}
		require.NoError(t, SetContext(ctx, o, "instance", "cluster"))
		require.Equal(t, clientID, p.Ctx.Token)
		require.Equal(t, "https://private.example", p.Ctx.WebServiceURL)
		require.Equal(t, "https://private.example/admin/kafkaconnect/", k.Ctx.ConnectURL)
		require.Equal(t, clientID, k.Ctx.ConnectAuthPass)
	}
	o.Gateway = "removed"
	require.Error(t, SetContext(ctx, o, "instance", "cluster"))
}
