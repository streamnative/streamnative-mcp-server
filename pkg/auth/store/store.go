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

package store

import (
	"errors"
	"fmt"

	"github.com/streamnative/streamnative-mcp-server/pkg/auth"
)

// ErrNoAuthenticationData indicates that stored authentication data is not available
var ErrNoAuthenticationData = errors.New("authentication data is not available")

// ErrUnsupportedAuthData ndicates that stored authentication data is unusable
var ErrUnsupportedAuthData = errors.New("authentication data is not usable")

// Store is responsible for persisting authorization grants
type Store interface {
	// SaveGrant stores an authorization grant for a given audience
	SaveGrant(audience string, grant auth.AuthorizationGrant) error

	// LoadGrant loads an authorization grant for a given audience
	LoadGrant(audience string) (*auth.AuthorizationGrant, error)

	// WhoAmI returns the current user name (or an error if nobody is logged in)
	WhoAmI(audience string) (string, error)

	// Logout deletes all stored credentials
	Logout() error
}

// ForServiceAccount isolates all audience lookups, including background token refresh,
// from other accounts and issuers sharing the same keyring.
func ForServiceAccount(s Store, issuer, clientID string) Store {
	return &accountStore{Store: s, prefix: fmt.Sprintf("account:%q:%q:", issuer, clientID)}
}

type accountStore struct {
	Store
	prefix string
}

func (s *accountStore) SaveGrant(a string, g auth.AuthorizationGrant) error {
	return s.Store.SaveGrant(s.prefix+a, g)
}
func (s *accountStore) LoadGrant(a string) (*auth.AuthorizationGrant, error) {
	return s.Store.LoadGrant(s.prefix + a)
}
func (s *accountStore) WhoAmI(a string) (string, error) { return s.Store.WhoAmI(s.prefix + a) }
