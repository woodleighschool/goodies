package authn

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"testing"

	"github.com/alexedwards/scs/v2"
	"github.com/woodleighschool/goodies/auth/v3/authz"
	"github.com/woodleighschool/goodies/auth/v3/internal/authtest"
	"github.com/woodleighschool/goodies/auth/v3/oidc"
)

type principalStore struct {
	principal *Principal
	identity  *PasswordIdentity
	err       error
	key       string
	email     string
	sso       oidc.Identity
	id        int64
}

func (s *principalStore) GetPrincipal(_ context.Context, id int64) (*Principal, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &Principal{ID: id}, nil
}

func (s *principalStore) GetPrincipalByAPIKey(_ context.Context, key string) (*Principal, error) {
	if s.err != nil {
		return nil, s.err
	}
	if key != s.key || key == "" {
		return nil, ErrPrincipalNotFound
	}
	return s.principal, nil
}

func (s *principalStore) GetPasswordIdentityByEmail(_ context.Context, email string) (*PasswordIdentity, error) {
	s.email = email
	return s.identity, s.err
}

func (s *principalStore) GetSSOPrincipal(_ context.Context, identity oidc.Identity) (*Principal, error) {
	s.sso = identity
	return s.principal, s.err
}

func (s *principalStore) SetAPIKey(_ context.Context, id int64, key string) error {
	if s.err != nil {
		return s.err
	}
	s.id, s.key = id, key
	return nil
}

func (s *principalStore) ClearAPIKey(_ context.Context, id int64) error {
	if s.err != nil {
		return s.err
	}
	s.id, s.key = id, ""
	return nil
}

func TestSessionLifecycle(t *testing.T) {
	sessions, ctx := authtest.Session(t)
	service := &Service{principals: &principalStore{}, sessions: sessions}
	sessions.Put(ctx, "anonymous-data", "value")
	oldToken, _, err := sessions.Commit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.startSession(ctx, &Principal{ID: 42}); err != nil {
		t.Fatal(err)
	}
	token, _, err := sessions.Commit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if token == oldToken {
		t.Fatal("login retained anonymous token")
	}
	oldCtx, err := sessions.Load(t.Context(), oldToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.currentPrincipal(oldCtx); !errors.Is(err, ErrNotAuthenticated) {
		t.Fatalf("old session: %v", err)
	}
	ctx, err = sessions.Load(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	principal, err := service.currentPrincipal(ctx)
	if err != nil || principal.ID != 42 {
		t.Fatalf("principal=%v error=%v", principal, err)
	}
	if err := service.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	ctx, err = sessions.Load(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.currentPrincipal(ctx); !errors.Is(err, ErrNotAuthenticated) {
		t.Fatalf("logged-out session: %v", err)
	}
}

func TestCurrentPrincipalDistinguishesMissingIdentityFromStoreFailure(t *testing.T) {
	broken := errors.New("store unavailable")
	for _, tc := range []struct {
		name              string
		storeErr, wantErr error
		destroy           bool
	}{
		{"missing", fmt.Errorf("lookup: %w", ErrPrincipalNotFound), ErrNotAuthenticated, true},
		{"unavailable", broken, broken, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessions, ctx := authtest.Session(t)
			sessions.Put(ctx, sessionUserIDKey, int64(42))
			service := &Service{principals: &principalStore{err: tc.storeErr}, sessions: sessions}
			if _, err := service.currentPrincipal(ctx); !errors.Is(err, tc.wantErr) {
				t.Fatalf("error=%v", err)
			}
			if got := sessions.GetInt64(ctx, sessionUserIDKey); (got == 0) != tc.destroy {
				t.Fatalf("session principal=%d", got)
			}
		})
	}
}

func TestMissingPrincipalPreservesSessionRevocationFailure(t *testing.T) {
	sessions, ctx := authtest.Session(t)
	service := &Service{principals: &principalStore{err: ErrPrincipalNotFound}, sessions: sessions}
	if _, err := service.startSession(ctx, &Principal{ID: 42}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := sessions.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	broken := errors.New("session store unavailable")
	sessions.Store = failingDeleteStore{Store: sessions.Store, err: broken}
	if _, err := service.currentPrincipal(ctx); !errors.Is(err, broken) {
		t.Fatalf("session revocation error = %v, want %v", err, broken)
	}
}

type failingDeleteStore struct {
	scs.Store
	err error
}

func (s failingDeleteStore) Delete(string) error { return s.err }

func TestAPIKeyRotationAndRevocation(t *testing.T) {
	store := &principalStore{principal: &Principal{ID: 42}}
	service := &Service{principals: store}
	if err := service.RotateAPIKey(t.Context(), 42); err != nil {
		t.Fatal(err)
	}
	old := store.key
	decoded, err := base64.RawURLEncoding.DecodeString(old)
	if err != nil || len(decoded) != 24 || store.id != 42 {
		t.Fatalf("invalid generated key: decoded length=%d error=%v", len(decoded), err)
	}
	if err := service.RotateAPIKey(t.Context(), 42); err != nil {
		t.Fatal(err)
	}
	if old == store.key {
		t.Fatal("rotation retained old key")
	}
	if _, err := service.authenticateAPIKey(t.Context(), old); !errors.Is(err, ErrNotAuthenticated) {
		t.Fatalf("old key: %v", err)
	}
	if p, err := service.authenticateAPIKey(t.Context(), store.key); err != nil || p.ID != 42 {
		t.Fatalf("new key: %v %v", p, err)
	}
	key := store.key
	if err := service.RevokeAPIKey(t.Context(), 42); err != nil {
		t.Fatal(err)
	}
	if _, err := service.authenticateAPIKey(t.Context(), key); !errors.Is(err, ErrNotAuthenticated) {
		t.Fatalf("revoked key: %v", err)
	}
	broken := errors.New("store unavailable")
	store.err = broken
	for _, err := range []error{service.RotateAPIKey(t.Context(), 42), service.RevokeAPIKey(t.Context(), 42)} {
		if !errors.Is(err, broken) {
			t.Fatalf("store error: %v", err)
		}
	}
	if _, err := service.authenticateAPIKey(t.Context(), "key"); !errors.Is(err, broken) {
		t.Fatalf("lookup error: %v", err)
	}
}

func TestPasswordAuthentication(t *testing.T) {
	const password = "correct horse battery staple"
	sessions, ctx := authtest.Session(t)
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	store := &principalStore{identity: &PasswordIdentity{ID: 42, PasswordHash: hash}}
	service, err := New(t.Context(), store, sessions, Config{})
	if err != nil {
		t.Fatal(err)
	}
	principal, err := service.authenticatePassword(ctx, LoginParams{Email: " person@example.invalid ", Password: password})
	if err != nil || principal.ID != 42 || store.email != "person@example.invalid" {
		t.Fatalf("principal=%v email=%q error=%v", principal, store.email, err)
	}
	if sessions.GetInt64(ctx, sessionUserIDKey) != 0 {
		t.Fatal("password authentication created session before admission")
	}
	for _, tc := range []struct {
		name, password string
		missing        bool
	}{
		{"wrong password", "incorrect password", false}, {"unknown identity", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.missing {
				store.err = fmt.Errorf("lookup: %w", ErrPrincipalNotFound)
			}
			p, err := service.authenticatePassword(ctx, LoginParams{Password: tc.password})
			if p != nil || !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("principal=%v error=%v", p, err)
			}
		})
	}
	broken := errors.New("store unavailable")
	store.err = broken
	if _, err := service.authenticatePassword(ctx, LoginParams{}); !errors.Is(err, broken) {
		t.Fatalf("store failure: %v", err)
	}
	store.err = nil
	store.identity.PasswordHash = "malformed"
	if p, err := service.authenticatePassword(ctx, LoginParams{}); p != nil || err == nil || errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("malformed hash: %v %v", p, err)
	}
}

func TestAuthenticateChecksCurrentAdmission(t *testing.T) {
	sessions, ctx := authtest.Session(t)
	sessions.Put(ctx, sessionUserIDKey, int64(42))
	store := &principalStore{principal: &Principal{ID: 42}, key: "synthetic-key"}
	var access authz.Access
	var lookupErr error
	service, err := New(ctx, store, sessions, Config{LoadPermissions: func(_ context.Context, id int64) (authz.Permissions, error) {
		if id != 42 {
			t.Fatalf("checked admission for %d", id)
		}
		return authz.Permissions{"users": access}, lookupErr
	}})
	if err != nil {
		t.Fatal(err)
	}
	broken := errors.New("permission store unavailable")
	for _, tc := range []struct {
		access    authz.Access
		err, want error
	}{
		{authz.Edit, nil, nil},
		{authz.View, nil, nil},
		{authz.None, nil, ErrNotAuthenticated},
		{authz.Edit, broken, broken},
	} {
		access, lookupErr = tc.access, tc.err
		for _, header := range []string{"", "Bearer synthetic-key"} {
			got, err := service.Authenticate(ctx, header)
			if got != nil && got.Permissions["users"] != tc.access {
				t.Fatalf("principal lost effective permissions: %+v", got)
			}
			if store.principal.Permissions != nil {
				t.Fatal("authentication modified the store's identity")
			}
			if !errors.Is(err, tc.want) || (got == nil) != (tc.want != nil) {
				t.Fatalf("header %q: principal=%v error=%v, want %v", header, got, err, tc.want)
			}
		}
	}
}

func TestNewRejectsMissingDependencies(t *testing.T) {
	sessions, _ := authtest.Session(t)
	if _, err := New(t.Context(), nil, sessions, Config{}); err == nil {
		t.Fatal("missing identity store accepted")
	}
	if _, err := New(t.Context(), &principalStore{}, nil, Config{}); err == nil {
		t.Fatal("missing session manager accepted")
	}
}
