package oidc

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/woodleighschool/goodies/auth/v3/internal/authtest"
	"golang.org/x/oauth2"
)

const (
	testTenant = "108da447-b78c-40a0-a83b-a6c49bc09412"
	testObject = "780df897-3520-4e45-adc1-a7419eebae90"
	testIssuer = "https://login.microsoftonline.com/" + testTenant + "/v2.0"
)

func TestEntraConfigRejectsAmbiguousAuthorities(t *testing.T) {
	sessions, ctx := authtest.Session(t)
	ctx = context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Transport: unexpectedDiscovery{t}})
	for _, cfg := range []Config{
		{EntraTenantID: "common"},
		{EntraTenantID: "00000000-0000-0000-0000-000000000000"},
		{EntraTenantID: testTenant, IssuerURL: "https://other.example.invalid"},
		{EntraTenantID: testTenant, EmailClaim: "preferred_username"},
		{EntraTenantID: testTenant, Scopes: []string{"openid"}},
	} {
		if client, err := New(ctx, sessions, cfg); err == nil || client != nil {
			t.Fatalf("accepted ambiguous Entra config %+v", cfg)
		}
	}
}

type unexpectedDiscovery struct{ t *testing.T }

func (d unexpectedDiscovery) RoundTrip(*http.Request) (*http.Response, error) {
	d.t.Fatal("ambiguous Entra configuration reached provider discovery")
	return nil, nil
}

func TestEntraIdentity(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		alter func(map[string]any)
	}{
		{"verified without email", nil},
		{"another tenant", func(c map[string]any) { c["tid"] = testObject }},
		{"another issuer", func(c map[string]any) { c["iss"] = "https://issuer.example.invalid" }},
		{"missing tenant", func(c map[string]any) { delete(c, "tid") }},
		{"missing object", func(c map[string]any) { delete(c, "oid") }},
		{"malformed object", func(c map[string]any) { c["oid"] = "synthetic-user" }},
		{"zero object", func(c map[string]any) { c["oid"] = "00000000-0000-0000-0000-000000000000" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := authtest.OIDCProvider(t, key, "email", func(c map[string]any) {
				c["iss"], c["tid"], c["oid"] = testIssuer, testTenant, strings.ToUpper(testObject)
				if tc.alter != nil {
					tc.alter(c)
				} else {
					delete(c, "email")
				}
			})
			sessions, ctx := authtest.Session(t)
			ctx = context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Transport: entraDiscovery{provider}})
			client, err := New(ctx, sessions, Config{
				EntraTenantID: strings.ToUpper(testTenant), ClientID: "client-id", ClientSecret: "synthetic-secret",
				RedirectURL: "https://app.example.invalid/callback",
			})
			if err != nil {
				t.Fatal(err)
			}
			start, err := client.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(start)
			if err != nil || u.Query().Get("scope") != "openid profile" {
				t.Fatalf("authorization URL %q, error %v", start, err)
			}
			identity, err := client.Complete(ctx, u.Query().Get("state"), u.Query().Get("nonce"))
			if tc.alter != nil {
				if err == nil || identity != nil {
					t.Fatalf("invalid identity accepted: %+v", identity)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if identity.Entra == nil || identity.Entra.TenantID.String() != testTenant || identity.Entra.ObjectID.String() != testObject ||
				identity.Issuer != testIssuer || identity.Subject != "synthetic-user" || identity.Email != "" {
				t.Fatalf("unexpected identity %+v", identity)
			}
		})
	}
}

// Only discovery uses the tenant URL. Token exchange and key lookup use the
// same local signing provider as the generic OIDC tests.
type entraDiscovery struct{ provider *httptest.Server }

func (d entraDiscovery) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.String() == testIssuer+"/.well-known/openid-configuration" {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(rec).Encode(map[string]string{
			"issuer": testIssuer, "authorization_endpoint": d.provider.URL + "/authorize",
			"token_endpoint": d.provider.URL + "/token", "jwks_uri": d.provider.URL + "/keys",
		})
		return rec.Result(), err
	}
	if strings.HasPrefix(req.URL.String(), d.provider.URL+"/") {
		return http.DefaultTransport.RoundTrip(req)
	}
	return nil, fmt.Errorf("unexpected OIDC request to %s", req.URL.Host)
}
