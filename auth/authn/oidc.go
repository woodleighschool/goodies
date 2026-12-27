package authn

import (
	"context"
	"errors"
	"fmt"
)

var errSSOEmailClaimEmpty = errors.New("identity provider returned no email claim")

// SSOEnabled reports whether the service has a configured OIDC provider.
func (s *Service) SSOEnabled() bool {
	return s.oidc != nil
}

// completeSSO admits a provisioned account before creating a session.
func (s *Service) completeSSO(ctx context.Context, state, code string) error {
	identity, err := s.oidc.Complete(ctx, state, code)
	if err != nil {
		return err
	}
	if identity.Email == "" {
		return errSSOEmailClaimEmpty
	}
	principal, err := s.principals.GetSSOPrincipalByEmail(ctx, identity.Email)
	if err != nil {
		return fmt.Errorf("lookup sso user: %w", err)
	}
	_, err = s.startSession(ctx, principal)
	return err
}
