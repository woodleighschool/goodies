package authhuma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/alexedwards/scs/v2"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/woodleighschool/goodies/auth/v3/authn"
	"github.com/woodleighschool/goodies/auth/v3/authz"
	"github.com/woodleighschool/goodies/auth/v3/internal/authtest"
)

const testSessionPath = "/v1" + sessionPath

type sessionStore struct {
	authn.Store
	identity authn.PasswordIdentity
}

func (s *sessionStore) GetPrincipal(_ context.Context, id int64) (*authn.Principal, error) {
	if id != s.identity.ID {
		return nil, authn.ErrPrincipalNotFound
	}
	return &s.identity.Principal, nil
}

func (s *sessionStore) GetPasswordIdentityByEmail(_ context.Context, email string) (*authn.PasswordIdentity, error) {
	if email != s.identity.Email {
		return nil, authn.ErrPrincipalNotFound
	}
	return &s.identity, nil
}

func TestSessionHTTPContract(t *testing.T) {
	// The adapter must accept credentials permitted by the application store.
	const password = ""
	hash, err := authn.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	principal := authn.Principal{ID: 42, Name: "Synthetic User", Email: "person@example.invalid"}
	store := &sessionStore{identity: authn.PasswordIdentity{Principal: principal, PasswordHash: hash}}
	sessions, _ := authtest.Session(t)
	var permissions authz.Permissions
	var admissionErr error
	var logs bytes.Buffer
	browser, err := authn.New(t.Context(), store, sessions, authn.Config{
		LoadPermissions: func(context.Context, int64) (authz.Permissions, error) { return permissions, admissionErr },
		Logger:          slog.New(slog.NewJSONHandler(&logs, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := sessionTestHandler(t, browser, sessions, slog.New(slog.NewJSONHandler(&logs, nil)))
	login := func() *httptest.ResponseRecorder {
		return sessionRequest(t, handler, http.MethodPost, `{"email":"person@example.invalid","password":"`+password+`"}`, nil)
	}
	denied := login()
	if denied.Code != http.StatusUnauthorized || len(denied.Result().Cookies()) != 0 {
		t.Fatalf("denied login = %d cookies=%v", denied.Code, denied.Result().Cookies())
	}
	admissionErr = errors.New("synthetic grant store failure")
	failed := login()
	if failed.Code != http.StatusInternalServerError || strings.Contains(failed.Body.String(), admissionErr.Error()) || !strings.Contains(logs.String(), admissionErr.Error()) {
		t.Fatalf("failed login = %d %s logs=%s", failed.Code, failed.Body.String(), logs.String())
	}
	admissionErr, permissions = nil, authz.Permissions{"users": authz.View}
	loggedIn := login()
	if loggedIn.Code != http.StatusOK {
		t.Fatalf("login = %d %s", loggedIn.Code, loggedIn.Body.String())
	}
	cookie := loggedIn.Result().Cookies()[0]
	var user authn.Principal
	if err := json.Unmarshal(loggedIn.Body.Bytes(), &user); err != nil || !reflect.DeepEqual(user, principal) {
		t.Fatalf("login principal = %+v error=%v", user, err)
	}
	current := sessionRequest(t, handler, http.MethodGet, "", cookie)
	var session sessionBody
	if err := json.Unmarshal(current.Body.Bytes(), &session); err != nil || current.Code != http.StatusOK || !reflect.DeepEqual(session.User, &principal) {
		t.Fatalf("session=%s error=%v", current.Body.String(), err)
	}
	// A lookup failure must not turn an authenticated session into an
	// anonymous success, or prevent the user from revoking the session.
	admissionErr = errors.New("current access unavailable")
	failed = sessionRequest(t, handler, http.MethodGet, "", cookie)
	if failed.Code != http.StatusInternalServerError || strings.Contains(failed.Body.String(), admissionErr.Error()) || !strings.Contains(logs.String(), admissionErr.Error()) {
		t.Fatalf("failed lookup = %d %s logs=%s", failed.Code, failed.Body.String(), logs.String())
	}
	logout := sessionRequest(t, handler, http.MethodDelete, "", cookie)
	if logout.Code != http.StatusNoContent {
		t.Fatalf("logout = %d %s", logout.Code, logout.Body.String())
	}
	admissionErr = nil
	current = sessionRequest(t, handler, http.MethodGet, "", cookie)
	session = sessionBody{}
	if err := json.Unmarshal(current.Body.Bytes(), &session); err != nil || current.Code != http.StatusOK || session.User != nil {
		t.Fatalf("logged-out session=%s error=%v", current.Body.String(), err)
	}
}

func sessionTestHandler(t *testing.T, flow *authn.Service, sessions *scs.SessionManager, logger *slog.Logger) http.Handler {
	t.Helper()
	router := http.NewServeMux()
	cfg := huma.DefaultConfig("test", "test")
	cfg.OpenAPIPath, cfg.DocsPath, cfg.SchemasPath = "", "", ""
	api := humago.New(router, cfg)
	session := huma.NewGroup(api, "/v1")
	passwordRouter := http.NewServeMux()
	password := huma.NewGroup(humago.New(passwordRouter, cfg), "/v1")
	RegisterSessions(session, password, flow, logger, "Session")
	if response := api.OpenAPI().Paths[testSessionPath].Post.Responses["429"]; response == nil || response.Headers["Retry-After"] == nil {
		t.Fatal("missing throttle retry contract")
	}
	if security := api.OpenAPI().Paths[testSessionPath].Delete.Security; len(security) != 0 {
		t.Fatal("logout requires admission")
	}

	root := http.NewServeMux()
	root.Handle("POST "+testSessionPath, authn.LimitPasswordLogin(sessions.LoadAndSave(passwordRouter)))
	root.Handle("/", sessions.LoadAndSave(router))
	return root
}

func sessionRequest(t *testing.T, handler http.Handler, method, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, testSessionPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
