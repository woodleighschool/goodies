package entra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"uuid"

	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	abstractions "github.com/microsoft/kiota-abstractions-go"
	msgraphsdk "github.com/microsoftgraph/msgraph-sdk-go"
	graphcore "github.com/microsoftgraph/msgraph-sdk-go-core"
	graphgroups "github.com/microsoftgraph/msgraph-sdk-go/groups"
	graphusers "github.com/microsoftgraph/msgraph-sdk-go/users"
)

const graphPageSize int32 = 999

// Config holds the credentials needed to call Microsoft Graph as an
// application.
type Config struct {
	TenantID         string
	ClientID         string
	ClientSecret     string
	TransitiveGroups bool
}

// Client fetches Entra users and groups from Microsoft Graph.
type Client struct {
	tenantID         uuid.UUID
	graph            *msgraphsdk.GraphServiceClient
	transitiveGroups bool
}

// NewClient returns a Graph SDK client authenticated with an Entra application.
func NewClient(cfg Config) (*Client, error) {
	tenantID, err := uuid.Parse(cfg.TenantID)
	if err != nil || tenantID == uuid.Nil() || len(cfg.TenantID) != 36 {
		return nil, errors.New("expected a nonzero Entra tenant GUID")
	}
	credential, err := azidentity.NewClientSecretCredential(
		tenantID.String(),
		cfg.ClientID,
		cfg.ClientSecret,
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("create Entra credential: %w", err)
	}
	graph, err := msgraphsdk.NewGraphServiceClientWithCredentials(credential, []string{"https://graph.microsoft.com/.default"})
	if err != nil {
		return nil, fmt.Errorf("create Microsoft Graph client: %w", err)
	}
	return &Client{tenantID: tenantID, graph: graph, transitiveGroups: cfg.TransitiveGroups}, nil
}

// Fetch builds a directory snapshot from Graph. It pages through users and
// groups, then resolves each user's direct or transitive group membership.
func (c *Client) Fetch(ctx context.Context) (Snapshot, error) {
	users, err := c.fetchUsers(ctx)
	if err != nil {
		return Snapshot{}, fmt.Errorf("fetch users: %w", err)
	}
	groups, err := c.fetchGroups(ctx)
	if err != nil {
		return Snapshot{}, fmt.Errorf("fetch groups: %w", err)
	}

	for batch := range slices.Chunk(users, 20) {
		if err := c.fetchMemberships(ctx, batch); err != nil {
			return Snapshot{}, fmt.Errorf("fetch memberships: %w", err)
		}
	}
	return Snapshot{TenantID: c.tenantID, Users: users, Groups: groups}, nil
}

func (c *Client) fetchUsers(ctx context.Context) ([]User, error) {
	page, err := c.graph.Users().Get(ctx, &graphusers.UsersRequestBuilderGetRequestConfiguration{
		QueryParameters: &graphusers.UsersRequestBuilderGetQueryParameters{
			Filter: new("userType eq 'Member'"),
			Select: []string{
				"id",
				"userPrincipalName",
				"mail",
				"mailNickname",
				"displayName",
				"givenName",
				"surname",
				"department",
				"accountEnabled",
			},
			Top: new(graphPageSize),
		},
	})
	if err != nil {
		return nil, err
	}

	var users []User
	for {
		if page == nil || page.GetValue() == nil {
			return nil, errors.New("missing user collection")
		}
		for _, user := range page.GetValue() {
			if user == nil || user.GetAccountEnabled() == nil {
				return nil, errors.New("missing Graph user or accountEnabled")
			}
			id, err := objectID(deref(user.GetId()))
			if err != nil {
				return nil, err
			}
			users = append(users, User{
				ExternalID:        id,
				UserPrincipalName: deref(user.GetUserPrincipalName()),
				Mail:              deref(user.GetMail()),
				MailNickname:      deref(user.GetMailNickname()),
				DisplayName:       deref(user.GetDisplayName()),
				GivenName:         deref(user.GetGivenName()),
				FamilyName:        deref(user.GetSurname()),
				Department:        deref(user.GetDepartment()),
				Enabled:           *user.GetAccountEnabled(),
			})
		}
		next := deref(page.GetOdataNextLink())
		if next == "" {
			break
		}
		page, err = c.graph.Users().WithUrl(next).Get(ctx, nil)
		if err != nil {
			return nil, err
		}
	}
	return users, nil
}

func (c *Client) fetchGroups(ctx context.Context) ([]Group, error) {
	page, err := c.graph.Groups().Get(ctx, &graphgroups.GroupsRequestBuilderGetRequestConfiguration{
		QueryParameters: &graphgroups.GroupsRequestBuilderGetQueryParameters{
			Select: []string{"id", "displayName", "mailNickname"},
			Top:    new(graphPageSize),
		},
	})
	if err != nil {
		return nil, err
	}

	var groups []Group
	for {
		if page == nil || page.GetValue() == nil {
			return nil, errors.New("missing group collection")
		}
		for _, group := range page.GetValue() {
			if group == nil {
				return nil, errors.New("missing Graph group")
			}
			id, err := objectID(deref(group.GetId()))
			if err != nil {
				return nil, err
			}
			groups = append(groups, Group{
				ExternalID:   id,
				DisplayName:  deref(group.GetDisplayName()),
				MailNickname: deref(group.GetMailNickname()),
			})
		}
		next := deref(page.GetOdataNextLink())
		if next == "" {
			break
		}
		page, err = c.graph.Groups().WithUrl(next).Get(ctx, nil)
		if err != nil {
			return nil, err
		}
	}
	return groups, nil
}

type membershipRequest struct {
	user     *User
	nextLink string
}

// Graph accepts up to 20 operations per batch. Follow pagination within the
// same batch so memory stays bounded and a failed page stops the entire sync.
func (c *Client) fetchMemberships(ctx context.Context, users []User) error {
	pending := make([]membershipRequest, len(users))
	for i := range users {
		pending[i].user = &users[i]
	}
	adapter := c.graph.GetAdapter()
	for len(pending) > 0 {
		batch := graphcore.NewBatchRequest(adapter)
		requests := make(map[string]*User, len(pending))
		for _, request := range pending {
			info, err := c.membershipRequestInfo(ctx, request)
			if err != nil {
				return err
			}
			// The group cast is an advanced query, including on subsequent pages.
			info.Headers.Add("ConsistencyLevel", "eventual")
			item, err := batch.AddBatchRequestStep(*info)
			if err != nil {
				return err
			}
			requests[*item.GetId()] = request.user
		}
		response, err := batch.Send(ctx, adapter)
		if err != nil {
			return err
		}
		pending = pending[:0]
		for _, item := range response.GetResponses() {
			id := deref(item.GetId())
			user := requests[id]
			if user == nil || item.GetStatus() == nil {
				return errors.New("invalid Graph batch response")
			}
			delete(requests, id)
			if status := *item.GetStatus(); status != http.StatusOK {
				return fmt.Errorf("memberships for %s returned HTTP %d", user.ExternalID, status)
			}
			page, err := membershipPage(item.GetBody())
			if err != nil {
				return fmt.Errorf("memberships for %s: %w", user.ExternalID, err)
			}
			for _, group := range page.Value {
				id, err := objectID(group.ID)
				if err != nil {
					return err
				}
				user.GroupExternalIDs = append(user.GroupExternalIDs, id)
			}
			if page.NextLink != "" {
				pending = append(pending, membershipRequest{user, page.NextLink})
			}
		}
		if len(requests) != 0 {
			return errors.New("incomplete Graph batch response")
		}
	}
	return nil
}

type membershipCollection struct {
	Value []struct {
		ID string `json:"id"`
	} `json:"value"`
	NextLink string `json:"@odata.nextLink"`
}

func membershipPage(body graphcore.RequestBody) (membershipCollection, error) {
	var page membershipCollection
	data, err := json.Marshal(body)
	if err != nil {
		return page, err
	}
	if err := json.Unmarshal(data, &page); err != nil {
		return page, err
	}
	if page.Value == nil {
		return page, errors.New("missing Graph membership collection")
	}
	return page, nil
}

func (c *Client) membershipRequestInfo(
	ctx context.Context,
	request membershipRequest,
) (*abstractions.RequestInformation, error) {
	user := c.graph.Users().ByUserId(request.user.ExternalID)
	if c.transitiveGroups {
		builder := user.TransitiveMemberOf().GraphGroup()
		if request.nextLink != "" {
			return builder.WithUrl(request.nextLink).ToGetRequestInformation(ctx, nil)
		}
		return builder.ToGetRequestInformation(
			ctx,
			&graphusers.ItemTransitiveMemberOfGraphGroupRequestBuilderGetRequestConfiguration{
				QueryParameters: &graphusers.ItemTransitiveMemberOfGraphGroupRequestBuilderGetQueryParameters{
					Count:  new(true),
					Select: []string{"id"},
					Top:    new(graphPageSize),
				},
			},
		)
	}

	builder := user.MemberOf().GraphGroup()
	if request.nextLink != "" {
		return builder.WithUrl(request.nextLink).ToGetRequestInformation(ctx, nil)
	}
	return builder.ToGetRequestInformation(
		ctx,
		&graphusers.ItemMemberOfGraphGroupRequestBuilderGetRequestConfiguration{
			QueryParameters: &graphusers.ItemMemberOfGraphGroupRequestBuilderGetQueryParameters{
				Count:  new(true),
				Select: []string{"id"},
				Top:    new(graphPageSize),
			},
		},
	)
}

func objectID(value string) (string, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil() || len(value) != 36 {
		return "", errors.New("invalid Graph object ID")
	}
	return id.String(), nil
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
