// Package authn authenticates principals and manages their credentials and sessions.
package authn

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/alexedwards/scs/v2"
	"github.com/woodleighschool/goodies/auth/v3/authz"
	authoidc "github.com/woodleighschool/goodies/auth/v3/oidc"
)

const sessionUserIDKey = "user_id"

// Authentication errors distinguish missing identities from invalid credentials.
var (
	ErrPrincipalNotFound  = errors.New("principal not found")
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrNotAuthenticated   = errors.New("not authenticated")
)

// Principal is the authenticated identity exposed to the application.
type Principal struct {
	ID          int64             `json:"id"`
	Email       string            `json:"email" format:"email"`
	Name        string            `json:"name"`
	Permissions authz.Permissions `db:"-" json:"-"`
}

// PasswordIdentity contains the principal and password hash needed for local login.
type PasswordIdentity struct {
	Principal
	PasswordHash string
}

// Store supplies eligible application identities and API-key persistence.
// Missing or ineligible identities return ErrPrincipalNotFound.
// GetSSOPrincipal matches the verified issuer and subject, or the Entra
// tenant and object ID. Email and name are display claims only.
type Store interface {
	GetPrincipal(context.Context, int64) (*Principal, error)
	GetPasswordIdentityByEmail(context.Context, string) (*PasswordIdentity, error)
	GetSSOPrincipal(context.Context, authoidc.Identity) (*Principal, error)
	GetPrincipalByAPIKey(context.Context, string) (*Principal, error)
	SetAPIKey(context.Context, int64, string) error
	ClearAPIKey(context.Context, int64) error
}

// Config supplies application admission and browser sign-in configuration.
type Config struct {
	// LoadPermissions resolves the current grants at login and on each request.
	// When set, at least one resource must grant access. When nil, the identity
	// store alone determines eligibility.
	LoadPermissions func(context.Context, int64) (authz.Permissions, error)
	// OIDC enables SSO when non-nil. Discovery completes before New returns.
	OIDC *authoidc.Config
	// SuccessRedirect defaults to "/"; FailureRedirect defaults to "/login".
	SuccessRedirect string
	FailureRedirect string
	// Logger defaults to slog.Default.
	Logger *slog.Logger
}

// Service authenticates and admits principals before creating or accepting sessions.
// Its configuration is immutable after construction.
type Service struct {
	principals      Store
	sessions        *scs.SessionManager
	oidc            *authoidc.Client
	loadPermissions func(context.Context, int64) (authz.Permissions, error)
	successRedirect string
	failureRedirect string
	logger          *slog.Logger
}

// New configures authentication, admission, sessions and optional OIDC discovery.
func New(ctx context.Context, principals Store, sessions *scs.SessionManager, cfg Config) (*Service, error) {
	if principals == nil || sessions == nil {
		return nil, errors.New("authentication requires an identity store and sessions")
	}
	if cfg.SuccessRedirect == "" {
		cfg.SuccessRedirect = "/"
	}
	if cfg.FailureRedirect == "" {
		cfg.FailureRedirect = "/login"
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	service := &Service{
		principals: principals, sessions: sessions,
		loadPermissions: cfg.LoadPermissions, successRedirect: cfg.SuccessRedirect, failureRedirect: cfg.FailureRedirect,
		logger: cfg.Logger,
	}
	if cfg.OIDC != nil {
		client, err := authoidc.New(ctx, sessions, *cfg.OIDC)
		if err != nil {
			return nil, err
		}
		service.oidc = client
	}
	return service, nil
}

// Authenticate resolves a browser session or bearer API key and checks current admission.
func (s *Service) Authenticate(ctx context.Context, authHeader string) (*Principal, error) {
	var principal *Principal
	var err error
	if token, ok := bearerToken(authHeader); ok {
		principal, err = s.authenticateAPIKey(ctx, token)
	} else {
		principal, err = s.currentPrincipal(ctx)
	}
	if err != nil {
		return nil, err
	}
	return s.admit(ctx, principal)
}

// Login verifies local credentials and admits the principal before creating a session.
func (s *Service) Login(ctx context.Context, params LoginParams) (*Principal, error) {
	principal, err := s.authenticatePassword(ctx, params)
	if err != nil {
		return nil, err
	}
	return s.startSession(ctx, principal)
}

func (s *Service) admit(ctx context.Context, identity *Principal) (*Principal, error) {
	if s.loadPermissions == nil {
		return identity, nil
	}
	permissions, err := s.loadPermissions(ctx, identity.ID)
	if err != nil {
		return nil, fmt.Errorf("load permissions: %w", err)
	}
	if !permissions.HasAccess() {
		return nil, ErrNotAuthenticated
	}
	// The store may reuse the identity across requests.
	principal := *identity
	principal.Permissions = permissions
	return &principal, nil
}

func (s *Service) currentPrincipal(ctx context.Context) (*Principal, error) {
	userID := s.sessions.GetInt64(ctx, sessionUserIDKey)
	if userID == 0 {
		return nil, ErrNotAuthenticated
	}
	principal, err := s.principals.GetPrincipal(ctx, userID)
	if errors.Is(err, ErrPrincipalNotFound) {
		if err := s.sessions.Destroy(ctx); err != nil {
			return nil, fmt.Errorf("destroy invalid session: %w", err)
		}
		return nil, ErrNotAuthenticated
	}
	if err != nil {
		return nil, fmt.Errorf("get session principal: %w", err)
	}
	return principal, nil
}

func (s *Service) startSession(ctx context.Context, identity *Principal) (*Principal, error) {
	principal, err := s.admit(ctx, identity)
	if err != nil {
		return nil, err
	}
	if err := s.sessions.RenewToken(ctx); err != nil {
		return nil, fmt.Errorf("renew session: %w", err)
	}
	s.sessions.Put(ctx, sessionUserIDKey, principal.ID)
	return principal, nil
}

// Logout revokes the active browser session.
func (s *Service) Logout(ctx context.Context) error {
	if err := s.sessions.Destroy(ctx); err != nil {
		return fmt.Errorf("destroy session: %w", err)
	}
	return nil
}

func bearerToken(authorization string) (string, bool) {
	scheme, value, ok := strings.Cut(authorization, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsAny(value, " \t\r\n") {
		return "", false
	}
	return value, true
}
