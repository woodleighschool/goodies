package authhuma

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/woodleighschool/goodies/auth/v3/authn"
	"github.com/woodleighschool/goodies/auth/v3/authz"
)

func TestAuthorizationHTTPBoundaries(t *testing.T) {
	var logs bytes.Buffer
	router := http.NewServeMux()
	api := humago.New(router, huma.DefaultConfig("test", "test"))
	users := ResourceAPI(api, slog.New(slog.NewJSONHandler(&logs, nil)), "users")
	huma.Get(users, "/users", func(context.Context, *struct{}) (*struct{}, error) {
		t.Fatal("unauthorized handler ran")
		return nil, nil
	})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/users", nil))
	if rec.Code != 401 || logs.Len() != 0 {
		t.Fatalf("anonymous status=%d logs=%s", rec.Code, logs.String())
	}
	ctx := authn.WithPrincipal(t.Context(), &authn.Principal{ID: 42, Permissions: authz.Permissions{"reports": authz.View}})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/users", nil))
	if rec.Code != 500 || !strings.Contains(logs.String(), authz.ErrUnknownResource.Error()) || strings.Contains(rec.Body.String(), authz.ErrUnknownResource.Error()) {
		t.Fatalf("invalid policy: %d %s logs=%s", rec.Code, rec.Body.String(), logs.String())
	}
}

func TestOperationMetadataAndResourcePolicy(t *testing.T) {
	router := http.NewServeMux()
	api := humago.New(router, huma.DefaultConfig("test", "test"))
	group := ResourceAPI(api, slog.New(slog.DiscardHandler), "users")
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		path := "/" + method
		huma.Register(group, huma.Operation{OperationID: method, Method: method, Path: path}, func(context.Context, *struct{}) (*struct{}, error) { return &struct{}{}, nil })
		op := api.OpenAPI().Paths[path].Get
		switch method {
		case http.MethodHead:
			op = api.OpenAPI().Paths[path].Head
		case http.MethodPost:
			op = api.OpenAPI().Paths[path].Post
		case http.MethodPut:
			op = api.OpenAPI().Paths[path].Put
		case http.MethodPatch:
			op = api.OpenAPI().Paths[path].Patch
		case http.MethodDelete:
			op = api.OpenAPI().Paths[path].Delete
		}
		want := authz.View
		if method != http.MethodGet && method != http.MethodHead {
			want = authz.Edit
		}
		if !reflect.DeepEqual(op.Extensions["x-authz"], map[string]any{"resource": "users", "access": string(want)}) {
			t.Fatalf("%s metadata=%v", method, op.Extensions)
		}
		if response := op.Responses["403"]; response == nil || response.Content["application/problem+json"] == nil {
			t.Fatalf("%s missing problem response", method)
		}
	}
	group = RequireAPI(api, slog.New(slog.DiscardHandler), authz.Requirement{Resource: "users", Access: authz.View}, authz.Requirement{Resource: "reports", Access: authz.Edit})
	huma.Register(group, huma.Operation{OperationID: "combined", Method: http.MethodGet, Path: "/combined", Extensions: map[string]any{"x-existing": "preserved"}}, func(context.Context, *struct{}) (*struct{}, error) { return &struct{}{}, nil })
	op := api.OpenAPI().Paths["/combined"].Get
	want := map[string]any{"all": []map[string]any{{"resource": "users", "access": "view"}, {"resource": "reports", "access": "edit"}}}
	if !reflect.DeepEqual(op.Extensions["x-authz"], want) || op.Extensions["x-existing"] != "preserved" {
		t.Fatalf("combined metadata=%v", op.Extensions)
	}
	registry := api.OpenAPI().Components.Schemas
	resourceSchema := registry.Schema(reflect.TypeFor[authz.Resource](), false, "")
	if resourceSchema.Type != "string" || len(resourceSchema.Enum) != 0 {
		t.Fatalf("resource leaked app catalogue: %+v", resourceSchema)
	}
	RegisterSchemas(registry)
	accessSchema := registry.Schema(reflect.TypeFor[authz.Access](), false, "")
	if !reflect.DeepEqual(accessSchema.Enum, []any{"none", "view", "edit"}) {
		t.Fatalf("access enum=%v", accessSchema.Enum)
	}
}

func TestGroupedAccess(t *testing.T) {
	for _, prefix := range []string{"", "/api"} {
		router := http.NewServeMux()
		api := humago.New(router, huma.DefaultConfig("test", "test"))
		logger := slog.New(slog.DiscardHandler)
		users := ResourceAPI(api, logger, "users")
		requirements := []authz.Requirement{{Resource: "users", Access: authz.View}, {Resource: "reports", Access: authz.Edit}}
		edit := RequireAPI(api, logger, requirements...)
		serve := func(context.Context, *struct{}) (*struct{}, error) { return &struct{}{}, nil }
		if prefix != "" {
			users = huma.NewGroup(users, prefix)
			edit = huma.NewGroup(edit, prefix)
		}
		huma.Get(users, "/users", serve)
		huma.Post(users, "/users", serve)
		huma.Get(edit, "/reports", serve)
		// Reusing the caller's slice must not change an already registered policy.
		requirements[1] = requirements[0]
		ctx := authn.WithPrincipal(t.Context(), &authn.Principal{ID: 42, Permissions: authz.Permissions{"users": authz.View, "reports": authz.None}})
		for _, tc := range []struct {
			method, path string
			want         int
		}{
			{http.MethodGet, "/users", http.StatusNoContent},
			{http.MethodPost, "/users", http.StatusForbidden},
			{http.MethodGet, "/reports", http.StatusForbidden},
		} {
			req := httptest.NewRequestWithContext(ctx, tc.method, prefix+tc.path, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Errorf("%s %s status=%d want=%d", req.Method, req.URL.Path, rec.Code, tc.want)
			}
		}
	}
}
