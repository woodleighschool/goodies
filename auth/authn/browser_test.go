package authn

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/alexedwards/scs/v2"
	"github.com/woodleighschool/goodies/auth/v2/authz"
	"github.com/woodleighschool/goodies/auth/v2/internal/authtest"
	authoidc "github.com/woodleighschool/goodies/auth/v2/oidc"
)

func TestBrowserSSOAdmissionAndRedirects(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, destination       string
		denied, wantSession     bool
		admissionErr, lookupErr error
		missingEmail            bool
	}{
		{name: "allowed", wantSession: true, destination: "/app/home"},
		{name: "missing email", missingEmail: true, destination: "/sign-in?from=app&sso_error=identity+provider+returned+no+email"},
		{name: "unprovisioned", lookupErr: ErrPrincipalNotFound, destination: "/sign-in?from=app&sso_error=no+account+for+this+identity"},
		{name: "lookup failed", lookupErr: errors.New("store unavailable"), destination: "/sign-in?from=app&sso_error=sso+sign-in+failed"},
		{name: "denied", denied: true, destination: "/sign-in?from=app&sso_error=no+account+for+this+identity"},
		{name: "failed", admissionErr: errors.New("synthetic admission failure"), destination: "/sign-in?from=app&sso_error=sso+sign-in+failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := authtest.OIDCProvider(t, key, "email", func(claims map[string]any) {
				if tc.missingEmail {
					delete(claims, "email")
				}
			})
			sessions, _ := authtest.Session(t)
			var logs bytes.Buffer
			permissions := authz.Permissions{"users": authz.View}
			if tc.denied {
				permissions["users"] = authz.None
			}
			admissionErr := tc.admissionErr
			store := &principalStore{principal: &Principal{ID: 42}, err: tc.lookupErr}
			browser, err := New(t.Context(), store, sessions, Config{
				OIDC: &authoidc.Config{IssuerURL: provider.URL, ClientID: "client-id", ClientSecret: "synthetic-secret", RedirectURL: "https://app.example.invalid/callback"},
				LoadPermissions: func(context.Context, int64) (authz.Permissions, error) {
					return permissions, admissionErr
				},
				SuccessRedirect: "/app/home", FailureRedirect: "/sign-in?from=app",
				Logger: slog.New(slog.NewJSONHandler(&logs, nil)),
			})
			if err != nil {
				t.Fatal(err)
			}
			handler := ssoTestHandler(browser, sessions)
			start := ssoRequest(t, handler, "/api/auth/sso/start", nil)
			authorize, err := url.Parse(start.Header().Get("Location"))
			if err != nil || start.Code != http.StatusFound {
				t.Fatalf("SSO start = %d %s error=%v", start.Code, start.Body.String(), err)
			}
			cookie := start.Result().Cookies()[0]
			query := authorize.Query()
			path := "/api/auth/sso/callback?" + url.Values{"state": {query.Get("state")}, "code": {query.Get("nonce")}}.Encode()
			callback := ssoRequest(t, handler, path, cookie)
			if callback.Code != http.StatusFound || callback.Header().Get("Location") != tc.destination {
				t.Fatalf("callback = %d %q", callback.Code, callback.Header().Get("Location"))
			}
			if !tc.missingEmail && store.email != "person@example.invalid" {
				t.Fatalf("SSO looked up %q", store.email)
			}
			for _, failure := range []error{tc.admissionErr, tc.lookupErr} {
				if failure != nil && !errors.Is(failure, ErrPrincipalNotFound) && !strings.Contains(logs.String(), failure.Error()) {
					t.Fatalf("missing operational error: %s", logs.String())
				}
			}
			if cookies := callback.Result().Cookies(); len(cookies) > 0 {
				cookie = cookies[0]
			}
			// Check session creation separately from current admission: denying the
			// next request would otherwise conceal an incorrectly created session.
			permissions["users"], admissionErr, store.err = authz.View, nil, nil
			session := ssoRequest(t, handler, "/session", cookie)
			var body ssoSessionBody
			if err := json.Unmarshal(session.Body.Bytes(), &body); err != nil || (body.User != nil) != tc.wantSession {
				t.Fatalf("SSO session = %s error=%v", session.Body.String(), err)
			}
		})
	}
}

func TestSSOConfiguration(t *testing.T) {
	sessions, ctx := authtest.Session(t)
	service, err := New(ctx, &principalStore{}, sessions, Config{})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	service.SSOStart(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/start", nil))
	if service.SSOEnabled() || rec.Code != http.StatusNotFound {
		t.Fatal("unconfigured SSO enabled")
	}
	if _, err := New(ctx, &principalStore{}, sessions, Config{OIDC: &authoidc.Config{}}); !errors.Is(err, authoidc.ErrNotConfigured) {
		t.Fatalf("empty configuration: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	if _, err := New(ctx, &principalStore{}, sessions, Config{OIDC: &authoidc.Config{IssuerURL: server.URL}}); err == nil {
		t.Fatal("discovery failure ignored")
	}
}

func TestBrowserSSOCallbackErrors(t *testing.T) {
	browser := &Service{failureRedirect: "/login"}
	for path, message := range map[string]string{
		"?error=access_denied": "access_denied",
		"?state=state-only":    "missing state or code",
	} {
		rec := httptest.NewRecorder()
		browser.SSOCallback(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/callback"+path, nil))
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login?sso_error="+url.QueryEscape(message) {
			t.Fatalf("callback = %d %q", rec.Code, rec.Header().Get("Location"))
		}
	}
}

func TestAuthenticateBearerPrecedence(t *testing.T) {
	sessions, ctx := authtest.Session(t)

	sessions.Put(ctx, sessionUserIDKey, int64(73))
	store := &principalStore{principal: &Principal{ID: 42}, key: "valid-key"}
	service, err := New(ctx, store, sessions, Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		header string
		wantID int64
	}{
		{"", 73}, {"Basic ignored", 73}, {"Bearer", 73}, {"Bearer ", 73},
		{"Bearer two tokens", 73}, {"Bearer\tvalid-key", 73},
		{"bEaReR   valid-key  ", 42}, {"Bearer invalid-key", 0},
	} {
		t.Run(tc.header, func(t *testing.T) {
			principal, err := service.Authenticate(ctx, tc.header)
			if tc.wantID == 0 {
				if !errors.Is(err, ErrNotAuthenticated) || principal != nil {
					t.Fatalf("principal=%v error=%v", principal, err)
				}
				return
			}
			if err != nil || principal.ID != tc.wantID {
				t.Fatalf("principal=%v error=%v", principal, err)
			}
		})
	}
}

type ssoSessionBody struct {
	User *Principal `json:"user,omitempty"`
}

func ssoTestHandler(service *Service, sessions *scs.SessionManager) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/auth/sso/start", service.SSOStart)
	mux.HandleFunc("GET /api/auth/sso/callback", service.SSOCallback)
	mux.HandleFunc("GET /session", func(w http.ResponseWriter, r *http.Request) {
		principal, _ := service.Authenticate(r.Context(), "")
		_ = json.NewEncoder(w).Encode(ssoSessionBody{User: principal})
	})
	return sessions.LoadAndSave(mux)
}

func ssoRequest(t *testing.T, handler http.Handler, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
