# GOodies

Shared Go and TypeScript libraries for Woodleigh School apps, including authentication, permissions, object storage and PostgreSQL locks.

## 🍬 Auth

`github.com/woodleighschool/goodies/auth/v3/authn` owns password hashing and verification, API-key credentials, SCS sessions, password-login throttling and OIDC. Construct one service with `authn.New(ctx, identities, sessions, config)`. The constructor completes OIDC discovery before returning.

Applications supply eligible identities through `authn.Store` and enforce their own password policy before calling `HashPassword`. A syntactically valid bearer token takes precedence over the loaded SCS session.

For resource-based admission, set `Config.LoadPermissions` to the authorization service's `EffectivePermissions` method. This requires access to at least 1 resource. Authentication loads the permissions once per request. Route guards and account responses read the same `Principal.Permissions` map. Only the principal ID goes into the session, so role changes apply on the next request.

Mount `authn.LimitPasswordLogin` once on the password login route before session loading and body validation. Apps with their own account model can call `authn.VerifyPassword` directly. Pass an empty hash for a missing account to do the same verification work and always reject the attempt. Mount `SSOStart` and `SSOCallback` at application-chosen routes. Applications own SCS persistence, cookies, cross-origin protection, destinations, account responses and resource endpoints.

`auth/v3/oidc` provides browser sign-in for apps with their own account and session models. It verifies the OIDC response. Use the issuer and subject together to look up a provisioned account. Email and name are display values and can change.

Set `oidc.Config.EntraTenantID` to the directory tenant GUID for Entra sign-in. This selects the tenant's Microsoft v2.0 issuer and requests `openid profile`. After token verification the client requires a matching tenant ID and a nonzero object ID. Only this mode populates `Identity.Entra`. Bind the account to that tenant and Graph user ID. A generic issuer cannot assert an Entra identity.

`auth/v3/http`, imported as `authhttp`, provides raw HTTP guards. `auth/v3/huma`, imported as `authhuma`, provides Huma guards, operation metadata and session endpoints. `ProtectedAPI` registers authentication and its OpenAPI security declaration together. Use `ResourceAPI` for view on reads and edit on writes, or `RequireAPI` for fixed requirements. `RegisterSessions` takes a session API and a throttled password API. The session API checks admission on GET and permits logout even after access is revoked. Core packages do not import Huma.

`auth/v3/authz` evaluates application-supplied grants against an application-owned resource catalogue using `none < view < edit`. Roles, group membership, identity persistence and resource definitions belong to applications. Call `authhuma.RegisterSchemas` before registering Huma operations that use authorization enums.

`@woodleighschool/authz` supplies TypeScript permission checks and optional React bindings under `@woodleighschool/authz/react`. Applications supply permission maps and own navigation, route guards and query integration.

## 🫧 Bloby

`github.com/woodleighschool/goodies/bloby` owns ingestion, immutable publication, delivery, deletion and abandoned-upload cleanup. Construct one service with `bloby.New(ctx, registry, config, logger)`. An uploader declares its content before sending it: `bloby.Content` carries the size, SHA-256 and CRC64NVME that `bloby.Digest` computes. Use `Begin` or `BeginDirect` with the declaration for client uploads, `Write` for server-generated content, and `Finalize` to publish an upload once storage holds the declared bytes. Applications authorize operations and own attachment relationships, validation and product endpoints. A prefix is a storage namespace and type guard; it does not establish authorization or ownership.

A single PUT is signed for the declared SHA-256 and length. S3 and the file transfer handler reject a body that fails either check. For multipart S3 uploads, each part URL is signed for that part's CRC64NVME. `Finalize` assembles the parts and checks the size and full-object CRC64NVME against the declaration. The recorded multipart SHA-256 comes from the uploader. The server reads up to 3072 bytes to detect the content type.

S3 providers must support checksum headers on presigned requests and full-object CRC64NVME multipart uploads. Bloby refuses to publish an object if S3 reports no whole-object checksum. Browser uploads send the signed `x-amz-checksum-*` header, which the bucket's CORS policy must allow.

An object keeps one key for life, `_objects/<id>/<filename>`. A replayed upload URL can only resend the bytes already there, and concurrent finalizers publish once. `Finalize` is idempotent and returns an error matching `ErrContentMismatch` when storage holds bytes other than the declared ones, or `ErrObjectNotFound` when the upload has not arrived; both also match `ErrInvalidInput`.

`Open` returns a stream. `Deliver` serves file ranges or redirects to a signed S3 URL. Mount `TransferHandler` for file transfers and run `RunCleanup(ctx)` in an application-owned goroutine. Cleanup expires pending uploads, removes orphaned bytes and aborts abandoned multipart uploads. Dedicate the file root or S3 bucket to Bloby.

List attachment-only prefixes in `Config.ReferencedPrefixes`. After the abandoned-upload interval, cleanup removes published objects under those prefixes unless an attachment retains them. Use `ON DELETE RESTRICT` or the default `NO ACTION` foreign key for saved attachments. Temporary rows such as upload ownership can use `ON DELETE CASCADE` to expire with the object. Leave browsable libraries out of the list.

`bloby/pgxstore` owns the PostgreSQL registry and its schema. Call `pgxstore.Migrate(ctx, pool)` before application migrations that reference storage objects. It applies the schema required by the dependency, using its own migration table and lock. Applications own migration timing and foreign keys. A pending object records its declaration, so only `Object.Available` says whether it is published. Reference constraints prevent deletion of attached content; application retention policy decides when available objects can be discarded. `DeleteUnreferenced` is best effort after a committed application mutation.

`bloby/huma` describes the upload action as a discriminated HTTP schema. `@woodleighschool/bloby-client` digests a blob for its declaration and executes direct or multipart transfers, including part checksums, part signing and retries. Applications provide endpoint callbacks and retain publication, attachment, cancellation UI, toasts and navigation.

## Entra

`github.com/woodleighschool/goodies/entra` reads Microsoft Graph with application credentials. Call `entra.NewClient` with a tenant ID, client ID and client secret. `Fetch` returns member users, groups and direct memberships. Set `TransitiveGroups` to include nested memberships. A failed page or batch item fails the snapshot.

Pass the same tenant GUID to Graph and OIDC. Applications own scheduling, reconciliation, eligibility and permissions. Keep each directory scoped to its tenant and match `User.ExternalID` to the verified Entra object ID.

## Listing

`github.com/woodleighschool/goodies/listing` defines the common query fields and page response. Embed `listing.Input` alongside endpoint filters. Its `Params` method converts 1-based page numbers to zero-based indexes. Pages default to 50 items and allow up to 1000. Map `listing.ErrInvalidInput` to HTTP 400.

`listing/pglist` builds PostgreSQL queries. Applications supply the authorized rows, filters, allowed sort keys and a stable default order ending in a unique key. Bind request values with `pglist.Where`. A requested sort replaces the direction of its matching expression and keeps the other default keys as tie-breakers.

`pglist.Collect[T]` runs separate count and page queries and decodes columns by name. The count includes all matching groups, even for an empty page. Reports can use `Query.BaseSQL` and `Query.Args` to aggregate the same filtered rows.

## Logging

`github.com/woodleighschool/goodies/logging` writes JSON through `slog`. Pass the output writer and a normalized level (`debug`, `info`, `warn` or `error`) to `logging.New`.

Mount `logging.Requests(logger)` after chi's request ID and client IP middleware. It records route patterns and uses `unmatched` for unknown paths. Panic logs include the stack and the recovered error message. For other panic values, only the type is recorded. A panic before response headers returns 500. A panic during a stream aborts the response.

Use `logging.RequestError` for operational failures. It logs canceled work at debug level when the request itself was canceled. Other errors and rejected requests stay visible. Callers own the contents of error messages and extra fields.

## 🔒 PostgreSQL Locks

`github.com/woodleighschool/goodies/pglock` owns the dedicated connection needed for a PostgreSQL advisory lock. `Locker.Try` skips work when another replica holds the key; `Locker.With` waits. Closing the connection releases the session lock, including after callback failure or panic. Work retains the full application pool. Applications choose lock keys and the work to serialize.

## 🧪 Testing Boundaries

Tests in `oidc` exercise the browser transaction and token verification. Tests in `authn` cover credentials, sessions and admission. The HTTP and Huma packages test their own adapters. Permission evaluation is tested without a database. Applications test their identity queries, password rules, roles and endpoint composition.

Bloby tests admission of declared bytes, replay, publication and cleanup on the file backend and on an in-process S3 fixture that applies the checksum checks real providers apply. PostgreSQL tests exercise actual constraints, concurrent state transitions, migration and reference-safe deletion.

`mise //bloby:test-s3` starts an isolated Garage service from the tracked configuration under `bloby/testdata/garage`, waits for it to be healthy, runs the provider interoperability test and removes the service. Local runs and CI use this task with Docker Compose.

`mise //bloby:test-s3-provider` runs the same test against an S3 endpoint named by `BLOBY_TEST_S3_ENDPOINT`, `BLOBY_TEST_S3_REGION`, `BLOBY_TEST_S3_BUCKET`, `BLOBY_TEST_S3_ACCESS_KEY` and `BLOBY_TEST_S3_SECRET_KEY`. `BLOBY_TEST_S3_PATH_STYLE=false` selects virtual-hosted addressing. It removes what it stores and never runs cleanup against the bucket.

The browser client tests transfers and cancellation. Applications test attachment and navigation behavior. Generic library behavior is not repeated through each application's full HTTP stack.

## 🛠️ Development

Use `mise install`, then `mise run deps` and `mise run check`. Mise installs the shared Git hooks for formatting, workflow checks, and conventional commit validation. The root Mise config owns tool versions and runs matching component tasks. Modules and packages include shared tasks from `.mise/` and add their own integration checks in `.mise.toml`. Run a component directly with commands such as `mise //auth:test`, `mise //bloby:tidy-check`, or `mise //packages/authz:build`.

Go module tasks use `GOWORK=off` so workspace resolution cannot hide missing dependencies. Node tasks share one workspace install and call the package's scripts. `mise run test-postgres` exercises Bloby's registry, paginated queries and advisory locks against PostgreSQL. Run a component's `test-postgres` task to target it individually.

## 📦 Releases

Release Please maintains one release PR with independent versions. Go tags use the module directory, for example `auth/v3.0.0` for `github.com/woodleighschool/goodies/auth/v3`. Frontend tags use `authz/vX.Y.Z` and `bloby-client/vX.Y.Z`. Released paths under `packages/*` publish to npm from their release tags through trusted publishing. Each package runs its checks in `prepublishOnly` and builds in `prepare`.

Use `fix` or `feat` for changes that should ship. Tooling chores alone do not trigger releases. Before 1.0, features bump the patch version and breaking changes bump the minor version.
