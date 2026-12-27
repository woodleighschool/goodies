package entra

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"uuid"

	"github.com/microsoft/kiota-abstractions-go/authentication"
	msgraphsdk "github.com/microsoftgraph/msgraph-sdk-go"
)

const (
	baseURL    = "https://graph.test/v1.0"
	testTenant = "ec2f3ce2-32e6-4009-909a-ad36dfd1dbcc"
	userOne    = "00000001-0000-4000-a001-000000000001"
	userTwo    = "00000002-0000-4000-a002-000000000002"
	groupOne   = "10000001-0000-4000-a001-000000000001"
	groupTwo   = "10000002-0000-4000-a002-000000000002"
	groupThree = "10000003-0000-4000-a003-000000000003"
)

func TestClientRequiresSpecificTenant(t *testing.T) {
	for _, tenant := range []string{"", "common", "example.invalid", uuid.Nil().String()} {
		if _, err := NewClient(Config{TenantID: tenant, ClientID: userOne, ClientSecret: "synthetic"}); err == nil {
			t.Fatalf("accepted tenant %q", tenant)
		}
	}
}

func TestClientFetchUsesGraphPagingAndBatchMembership(t *testing.T) {
	transport := &graphFetchTransport{t: t}
	httpClient := &http.Client{Transport: transport}
	client := newTestClient(t, httpClient, false)

	snapshot, err := client.Fetch(t.Context())
	if err != nil {
		t.Fatalf("Fetch returned error: %v", err)
	}
	if snapshot.TenantID.String() != testTenant {
		t.Fatalf("tenant = %s", snapshot.TenantID)
	}
	if transport.batchCalls != 2 {
		t.Fatalf("batch calls = %d, want 2 for membership pagination", transport.batchCalls)
	}

	wantUsers := []User{
		{
			ExternalID:        userOne,
			UserPrincipalName: "one@example.invalid",
			Mail:              "one@example.invalid",
			MailNickname:      "one",
			DisplayName:       "One",
			GivenName:         "User",
			FamilyName:        "One",
			Department:        "IT",
			Enabled:           true,
			GroupExternalIDs:  []string{groupOne, groupThree},
		},
		{
			ExternalID:        userTwo,
			UserPrincipalName: "two@example.invalid",
			DisplayName:       "Two",
			Enabled:           false,
			GroupExternalIDs:  []string{groupTwo},
		},
	}
	if !reflect.DeepEqual(snapshot.Users, wantUsers) {
		t.Fatalf("users = %#v, want %#v", snapshot.Users, wantUsers)
	}
	wantGroups := []Group{
		{ExternalID: groupOne, DisplayName: "Group 1", MailNickname: "group-1"},
		{ExternalID: groupTwo, DisplayName: "Group 2"},
		{ExternalID: groupThree, DisplayName: "Group 3"},
	}
	if !reflect.DeepEqual(snapshot.Groups, wantGroups) {
		t.Fatalf("groups = %#v, want %#v", snapshot.Groups, wantGroups)
	}
}

type graphFetchTransport struct {
	t          *testing.T
	batchCalls int
}

func (f *graphFetchTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	switch req.URL.Path {
	case "/v1.0/users":
		return f.users(req), nil
	case "/v1.0/groups":
		return f.groups(req), nil
	case "/v1.0/$batch":
		return f.batch(req), nil
	default:
		return nil, errors.New("unexpected Graph request: " + req.URL.String())
	}
}

func (f *graphFetchTransport) users(req *http.Request) *http.Response {
	if filter := req.URL.Query().Get("$filter"); filter != "userType eq 'Member'" {
		f.t.Fatalf("user filter = %q", filter)
	}
	if req.URL.Query().Get("$skiptoken") == "users-2" {
		return jsonResponse(map[string]any{
			"value": []map[string]any{{
				"id":                userTwo,
				"userPrincipalName": "two@example.invalid",
				"displayName":       "Two",
				"accountEnabled":    false,
			}},
		})
	}
	checkSelectedFields(f.t, req, []string{
		"id",
		"userPrincipalName",
		"mail",
		"mailNickname",
		"displayName",
		"givenName",
		"surname",
		"department",
		"accountEnabled",
	})
	return jsonResponse(map[string]any{
		"@odata.nextLink": baseURL + "/users?$select=id,userPrincipalName,mail,mailNickname,displayName,givenName,surname,department,accountEnabled&$filter=userType%20eq%20%27Member%27&$top=999&$skiptoken=users-2",
		"value": []map[string]any{{
			"id":                userOne,
			"userPrincipalName": "one@example.invalid",
			"mail":              "one@example.invalid",
			"mailNickname":      "one",
			"displayName":       "One",
			"givenName":         "User",
			"surname":           "One",
			"department":        "IT",
			"accountEnabled":    true,
		}},
	})
}

func (f *graphFetchTransport) groups(req *http.Request) *http.Response {
	if req.URL.Query().Get("$skiptoken") == "groups-2" {
		return jsonResponse(map[string]any{
			"value": []map[string]any{
				{"id": groupTwo, "displayName": "Group 2"},
				{"id": groupThree, "displayName": "Group 3"},
			},
		})
	}
	checkSelectedFields(f.t, req, []string{"id", "displayName", "mailNickname"})
	return jsonResponse(map[string]any{
		"@odata.nextLink": baseURL + "/groups?$select=id,displayName,mailNickname&$top=999&$skiptoken=groups-2",
		"value": []map[string]any{{
			"id":           groupOne,
			"displayName":  "Group 1",
			"mailNickname": "group-1",
		}},
	})
}

func (f *graphFetchTransport) batch(req *http.Request) *http.Response {
	f.batchCalls++
	var body testBatchRequestBody
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		f.t.Fatalf("decode batch request: %v", err)
	}
	responses := make([]map[string]any, 0, len(body.Requests))
	for _, request := range body.Requests {
		requestURL, err := url.QueryUnescape(request.URL)
		if err != nil {
			f.t.Fatalf("decode batch URL %q: %v", request.URL, err)
		}
		checkGroupQuery(f.t, requestURL, request.Headers)
		responses = append([]map[string]any{{
			"id":      request.ID,
			"status":  http.StatusOK,
			"headers": map[string]string{"Content-Type": "application/json"},
			"body":    f.membershipResponse(requestURL),
		}}, responses...)
	}
	return jsonResponse(map[string]any{"responses": responses})
}

func (f *graphFetchTransport) membershipResponse(requestURL string) map[string]any {
	switch {
	case strings.Contains(requestURL, "/users/"+userOne+"/memberOf/graph.group") &&
		strings.Contains(requestURL, "$skiptoken=membership-2"):
		return map[string]any{"value": []map[string]any{{"id": groupThree}}}
	case strings.Contains(requestURL, "/users/"+userOne+"/memberOf/graph.group"):
		return map[string]any{
			"@odata.nextLink": baseURL + "/users/" + userOne + "/memberOf/graph.group?$count=true&$select=id&$top=999&$skiptoken=membership-2",
			"value":           []map[string]any{{"id": groupOne}},
		}
	case strings.Contains(requestURL, "/users/"+userTwo+"/memberOf/graph.group"):
		return map[string]any{"value": []map[string]any{{"id": groupTwo}}}
	default:
		f.t.Fatalf("unexpected membership request URL %q", requestURL)
		return nil
	}
}

func TestClientFetchUsesTransitiveGroupRelationship(t *testing.T) {
	var membershipURL string
	httpClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/v1.0/users":
			return jsonResponse(map[string]any{
				"value": []map[string]any{{
					"id":                userOne,
					"userPrincipalName": "one@example.invalid",
					"displayName":       "One",
					"accountEnabled":    true,
				}},
			}), nil
		case "/v1.0/groups":
			return jsonResponse(map[string]any{"value": []map[string]any{}}), nil
		case "/v1.0/$batch":
			var body testBatchRequestBody
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Fatalf("decode batch request: %v", err)
			}
			if len(body.Requests) != 1 {
				t.Fatalf("batch request count = %d, want 1", len(body.Requests))
			}
			membershipURL, _ = url.QueryUnescape(body.Requests[0].URL)
			checkGroupQuery(t, membershipURL, body.Requests[0].Headers)
			return jsonResponse(map[string]any{
				"responses": []map[string]any{{
					"id":      body.Requests[0].ID,
					"status":  http.StatusOK,
					"headers": map[string]string{"Content-Type": "application/json"},
					"body":    map[string]any{"value": []map[string]any{}},
				}},
			}), nil
		default:
			return nil, errors.New("unexpected Graph request: " + req.URL.String())
		}
	})}
	client := newTestClient(t, httpClient, true)

	if _, err := client.Fetch(t.Context()); err != nil {
		t.Fatalf("Fetch returned error: %v", err)
	}
	if !strings.Contains(membershipURL, "/users/"+userOne+"/transitiveMemberOf/graph.group") {
		t.Fatalf("membership URL = %q, want transitiveMemberOf group cast", membershipURL)
	}
}

func newTestClient(
	t *testing.T,
	httpClient *http.Client,
	transitiveGroups bool,
) *Client {
	t.Helper()
	adapter, err := msgraphsdk.NewGraphRequestAdapterWithParseNodeFactoryAndSerializationWriterFactoryAndHttpClient(
		&authentication.AnonymousAuthenticationProvider{},
		nil,
		nil,
		httpClient,
	)
	if err != nil {
		t.Fatalf("create Graph request adapter: %v", err)
	}
	adapter.SetBaseUrl(baseURL)
	return &Client{tenantID: uuid.MustParse(testTenant), graph: msgraphsdk.NewGraphServiceClient(adapter), transitiveGroups: transitiveGroups}
}

func checkSelectedFields(t *testing.T, req *http.Request, want []string) {
	t.Helper()
	got := strings.Split(req.URL.Query().Get("$select"), ",")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("$select = %#v, want %#v", got, want)
	}
}

type testBatchRequestBody struct {
	Requests []struct {
		ID      string            `json:"id"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	} `json:"requests"`
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func jsonResponse(body any) *http.Response {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		panic(err)
	}
	return &http.Response{
		StatusCode:    http.StatusOK,
		Status:        "200 OK",
		Header:        http.Header{"Content-Type": []string{"application/json"}},
		Body:          io.NopCloser(&buf),
		ContentLength: int64(buf.Len()),
	}
}

func checkGroupQuery(t *testing.T, address string, headers map[string]string) {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil || u.Query().Get("$count") != "true" || u.Query().Get("$select") != "id" {
		t.Fatalf("unexpected group query %q", address)
	}
	for key, value := range headers {
		if strings.EqualFold(key, "ConsistencyLevel") && value == "eventual" {
			return
		}
	}
	t.Fatalf("group cast missing consistency header: %v", headers)
}

// A partial snapshot would revoke absent users and grants during reconciliation.
func TestFetchRejectsPartialSnapshots(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
		body map[string]any
	}{
		{"missing user collection", "/v1.0/users", map[string]any{}},
		{"missing account state", "/v1.0/users", map[string]any{"value": []map[string]any{{"id": userOne}}}},
		{"missing group page", "/v1.0/groups", map[string]any{"value": nil}},
		{"malformed group ID", "/v1.0/groups", map[string]any{"value": []map[string]any{{"id": "group"}}}},
		{"missing response", "/v1.0/$batch", nil},
		{"missing status", "/v1.0/$batch", map[string]any{"body": map[string]any{"value": []any{}}}},
		{"throttled", "/v1.0/$batch", map[string]any{"status": http.StatusTooManyRequests}},
		{"missing membership collection", "/v1.0/$batch", map[string]any{"status": http.StatusOK, "body": map[string]any{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &graphFetchTransport{t: t}
			client := newTestClient(t, &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != tc.path {
					return f.RoundTrip(req)
				}
				if tc.path != "/v1.0/$batch" {
					if req.URL.Query().Get("$skiptoken") == "" {
						return f.RoundTrip(req)
					}
					return jsonResponse(tc.body), nil
				}
				if f.batchCalls == 0 {
					return f.RoundTrip(req)
				}
				var body testBatchRequestBody
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				var responses []map[string]any
				if tc.body != nil {
					tc.body["id"] = body.Requests[0].ID
					responses = append(responses, tc.body)
				}
				return jsonResponse(map[string]any{"responses": responses}), nil
			})}, false)
			got, err := client.Fetch(t.Context())
			if err == nil || !reflect.DeepEqual(got, Snapshot{}) {
				t.Fatalf("Fetch() = %+v, %v, want empty snapshot and error", got, err)
			}
		})
	}
}

func TestFetchSplitsMembershipRequestsAtGraphLimit(t *testing.T) {
	var users []map[string]any
	for range 21 {
		users = append(users, map[string]any{"id": uuid.New().String(), "accountEnabled": true})
	}
	var batches []int
	client := newTestClient(t, &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/v1.0/users":
			return jsonResponse(map[string]any{"value": users}), nil
		case "/v1.0/groups":
			return jsonResponse(map[string]any{"value": []any{}}), nil
		case "/v1.0/$batch":
			var body testBatchRequestBody
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			batches = append(batches, len(body.Requests))
			var responses []map[string]any
			for _, item := range body.Requests {
				responses = append(responses, map[string]any{"id": item.ID, "status": http.StatusOK, "body": map[string]any{"value": []any{}}})
			}
			return jsonResponse(map[string]any{"responses": responses}), nil
		}
		return nil, errors.New("unexpected Graph request")
	})}, false)
	got, err := client.Fetch(t.Context())
	if err != nil || len(got.Users) != len(users) || !reflect.DeepEqual(batches, []int{20, 1}) {
		t.Fatalf("got %d users in batches %v, error %v", len(got.Users), batches, err)
	}
}
