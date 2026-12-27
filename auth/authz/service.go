package authz

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
)

// Store supplies raw direct and inherited grants for a principal.
type Store interface {
	Grants(context.Context, int64) ([]Grant, error)
}

// Service evaluates grants against an immutable resource catalogue.
type Service struct {
	store    Store
	defaults Permissions
}

// NewService copies a nonempty catalogue of unique, nonblank resources.
func NewService(store Store, resources []Resource) (*Service, error) {
	if len(resources) == 0 {
		return nil, errors.New("authorization resource catalogue is empty")
	}
	catalogue := make(Permissions, len(resources))
	for _, resource := range resources {
		if strings.TrimSpace(string(resource)) == "" {
			return nil, fmt.Errorf("%w: resource is empty", ErrUnknownResource)
		}
		if _, exists := catalogue[resource]; exists {
			return nil, fmt.Errorf("duplicate authorization resource %q", resource)
		}
		catalogue[resource] = None
	}
	return &Service{store: store, defaults: catalogue}, nil
}

// EffectivePermissions returns every resource, taking the highest granted access.
// An invalid grant or store error discards the entire result.
func (s *Service) EffectivePermissions(ctx context.Context, principalID int64) (Permissions, error) {
	grants, err := s.store.Grants(ctx, principalID)
	if err != nil {
		return nil, fmt.Errorf("get authorization grants: %w", err)
	}
	permissions := maps.Clone(s.defaults)
	for _, grant := range grants {
		if err := permissions.validate(grant.Resource, grant.Access); err != nil {
			return nil, err
		}
		if grant.Access.level() > permissions[grant.Resource].level() {
			permissions[grant.Resource] = grant.Access
		}
	}
	return permissions, nil
}

// Permissions holds the effective access for every resource for one request.
type Permissions map[Resource]Access

// HasAccess reports whether any resource grants view or edit access.
func (p Permissions) HasAccess() bool {
	for _, access := range p {
		if access == View || access == Edit {
			return true
		}
	}
	return false
}

// CanAll checks every requirement against the same grants. Invalid requirements
// are errors even when an earlier requirement would already deny access.
func (p Permissions) CanAll(requirements ...Requirement) (bool, error) {
	allowed := true
	for _, requirement := range requirements {
		if err := p.validate(requirement.Resource, requirement.Access); err != nil {
			return false, err
		}
		if p[requirement.Resource].level() < requirement.Access.level() {
			allowed = false
		}
	}
	return allowed, nil
}

func (p Permissions) validate(resource Resource, access Access) error {
	if _, exists := p[resource]; !exists {
		return fmt.Errorf("%w: %q", ErrUnknownResource, resource)
	}
	if access.level() < 0 {
		return fmt.Errorf("%w: %q", ErrInvalidAccess, access)
	}
	return nil
}
