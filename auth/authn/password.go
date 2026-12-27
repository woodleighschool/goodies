package authn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/alexedwards/argon2id"
)

// Password hashes use 64 MiB of memory and 3 Argon2id iterations.
var passwordParams = &argon2id.Params{
	Memory: 64 * 1024, Iterations: 3, Parallelism: 1, SaltLength: 16, KeyLength: 32,
}

// HashPassword returns an encoded Argon2id hash for password.
func HashPassword(password string) (string, error) {
	return argon2id.CreateHash(password, passwordParams)
}

// Construct the dummy once, on the first verification regardless of whether
// the account exists. Each missing account still costs a real password check.
var dummyPasswordHash = sync.OnceValues(func() (string, error) { return HashPassword("") })

// VerifyPassword reports whether password matches an encoded Argon2id hash.
// Pass an empty hash for a missing account. It never matches.
func VerifyPassword(password string, encoded string) (bool, error) {
	dummy, err := dummyPasswordHash()
	if err != nil {
		return false, err
	}
	if encoded == "" {
		_, err := argon2id.ComparePasswordAndHash(password, dummy)
		return false, err
	}
	return argon2id.ComparePasswordAndHash(password, encoded)
}

// LoginParams contains a local-login attempt.
type LoginParams struct {
	Email    string
	Password string
}

// authenticatePassword verifies local credentials without creating a session.
func (s *Service) authenticatePassword(ctx context.Context, params LoginParams) (*Principal, error) {
	identity, err := s.principals.GetPasswordIdentityByEmail(ctx, strings.TrimSpace(params.Email))
	if errors.Is(err, ErrPrincipalNotFound) {
		identity = &PasswordIdentity{}
	} else if err != nil {
		return nil, fmt.Errorf("get password identity: %w", err)
	}
	valid, err := VerifyPassword(params.Password, identity.PasswordHash)
	if err != nil {
		return nil, fmt.Errorf("verify password: %w", err)
	}
	if !valid {
		return nil, ErrInvalidCredentials
	}
	return &identity.Principal, nil
}
