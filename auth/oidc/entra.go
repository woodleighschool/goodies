package oidc

import (
	"errors"
	"fmt"
	"uuid"
)

// EntraIdentity identifies the user's directory object across app registrations.
// The OIDC subject is specific to the client and cannot be joined to Graph.
type EntraIdentity struct {
	TenantID uuid.UUID
	ObjectID uuid.UUID
}

func entraIdentity(tenantID uuid.UUID, claims map[string]any) (*EntraIdentity, error) {
	tid, _ := claims["tid"].(string)
	tenant, err := entraID(tid)
	if err != nil || tenant != tenantID {
		return nil, errors.New("id token does not identify the configured Entra tenant")
	}
	oid, _ := claims["oid"].(string)
	object, err := entraID(oid)
	if err != nil {
		return nil, fmt.Errorf("id token Entra object: %w", err)
	}
	return &EntraIdentity{TenantID: tenant, ObjectID: object}, nil
}

func entraID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil || id == uuid.Nil() || len(s) != 36 {
		return uuid.Nil(), errors.New("expected a nonzero GUID")
	}
	return id, nil
}
