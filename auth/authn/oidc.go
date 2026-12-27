package authn

import (
	"context"
	"fmt"
)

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
	principal, err := s.principals.GetSSOPrincipal(ctx, *identity)
	if err != nil {
		return fmt.Errorf("lookup sso user: %w", err)
	}
	_, err = s.startSession(ctx, principal)
	return err
}
