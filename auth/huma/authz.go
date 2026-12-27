package authhuma

import (
	"log/slog"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"
	"github.com/woodleighschool/goodies/auth/v3/authn"
	"github.com/woodleighschool/goodies/auth/v3/authz"
	"github.com/woodleighschool/goodies/auth/v3/internal/authlog"
)

// ResourceAPI applies the conventional view-for-reads, edit-for-writes policy
// for one resource. Callers use [RequireAPI] for exceptions.
func ResourceAPI(api huma.API, logger *slog.Logger, resource authz.Resource) *huma.Group {
	view := []authz.Requirement{{Resource: resource, Access: authz.View}}
	edit := []authz.Requirement{{Resource: resource, Access: authz.Edit}}
	return authorizedGroup(api, logger, func(method string) []authz.Requirement {
		switch method {
		case http.MethodGet, http.MethodHead:
			return view
		default:
			return edit
		}
	})
}

// RequireAPI applies fixed requirements to every operation registered on the group.
func RequireAPI(api huma.API, logger *slog.Logger, requirements ...authz.Requirement) *huma.Group {
	requirements = slices.Clone(requirements)
	return authorizedGroup(api, logger, func(string) []authz.Requirement { return requirements })
}

type policy func(method string) []authz.Requirement

func authorizedGroup(api huma.API, logger *slog.Logger, required policy) *huma.Group {
	group := huma.NewGroup(api)
	// Huma can apply modifiers to copies of the operation for prefixed routes.
	// Enforce access in the group's middleware independently of documentation.
	group.UseMiddleware(authorize(api, logger, required))
	group.UseSimpleModifier(func(op *huma.Operation) {
		declareAccess(api, op, required(op.Method))
	})
	return group
}

func declareAccess(api huma.API, op *huma.Operation, requirements []authz.Requirement) {
	if op.Extensions == nil {
		op.Extensions = map[string]any{}
	}
	op.Extensions["x-authz"] = requirementExtension(requirements)
	declareErrorResponse(api, op, http.StatusForbidden)
}

func authorize(api huma.API, logger *slog.Logger, required policy) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		principal, err := authn.RequirePrincipal(ctx.Context())
		if err != nil {
			_ = huma.WriteErr(api, ctx, http.StatusUnauthorized, "not authenticated")
			return
		}
		allowed, err := principal.Permissions.CanAll(required(ctx.Operation().Method)...)
		if err != nil {
			authlog.RequestError(ctx.Context(), logger, "authorization failed", err, "operation", ctx.Operation().OperationID)
			_ = huma.WriteErr(api, ctx, http.StatusInternalServerError, "authorization failed")
			return
		}
		if !allowed {
			_ = huma.WriteErr(api, ctx, http.StatusForbidden, "forbidden")
			return
		}
		next(ctx)
	}
}

func requirementExtension(requirements []authz.Requirement) map[string]any {
	values := make([]map[string]any, len(requirements))
	for i, requirement := range requirements {
		values[i] = map[string]any{
			"resource": string(requirement.Resource),
			"access":   string(requirement.Access),
		}
	}
	if len(values) == 1 {
		return values[0]
	}
	return map[string]any{"all": values}
}
