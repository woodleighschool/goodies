// Package entra reads Microsoft Entra directories from Microsoft Graph.
package entra

import "uuid"

// Snapshot contains the users, groups and memberships of a tenant.
type Snapshot struct {
	TenantID uuid.UUID
	Users    []User
	Groups   []Group
}

// User is a directory member. ExternalID is the Graph object ID.
type User struct {
	ExternalID        string
	UserPrincipalName string
	Mail              string
	MailNickname      string
	DisplayName       string
	GivenName         string
	FamilyName        string
	Department        string
	Enabled           bool
	GroupExternalIDs  []string
}

// Group is a directory group identified by its Graph object ID.
type Group struct {
	ExternalID   string
	DisplayName  string
	MailNickname string
}
