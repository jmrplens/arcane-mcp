// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package arcanescan reads a checkout of getarcaneapp/arcane with go/ast and
// reports what its source registers: every Huma operation (operationId,
// method, path, Hidden, and the authorization it declares) and every Echo
// route (method, path and the authorization of its group and route
// middlewares), plus every place a handler or service checks a permission
// itself (the in-handler sites). Nothing in the checkout is built or
// written: cmd/gen_permissions and cmd/audit_routes both read Arcane through
// it, so the permission table and the route audit see the same
// registrations.
//
// What the scan understands is what Arcane's backend writes at the vendored
// release; the other shapes below are refused (a finding), and what the
// scan does not look at is listed last:
//
//   - a registration is a call of huma.Register, middleware.RegisterWithPermission,
//     middleware.RegisterWithActionPermissions (Arcane v3: the permission
//     the value of one query parameter chooses, from a map literal) or
//     handlerutil.RegisterSecured (pkg/utils/handlerutil up to v2,
//     pkg/handlerutil since v3); its operation is a huma.Operation
//     literal, a call of a function that returns one (handlerutil.Operation,
//     a package's own helper) with its arguments bound, or a local variable
//     holding either, with the field assignments made to it before the call,
//     or middleware.RequireGlobalAdmin(api, op) and RequireSudo(api, op),
//     which return op with their check appended (Arcane v3), or a call of
//     a function literal a local holds (the SCIM operations of
//     Arcane v3.5.0: protocol(operationID, method, path, summary, status)),
//     read with its parameters bound to the call's arguments and the
//     variables it captures as they are where the call is.
//     An operation it cannot resolve, a call of huma.Register whose
//     operation is a parameter outside those two wrappers (a wrapper it does
//     not know), Huma's convenience registrars (huma.Get, Post, Put,
//     Patch, Delete, Head), a call of a function value a parameter holds,
//     and a local function literal assigned more than once (or after the
//     call), variadic, called with another number of arguments, with other
//     than one return statement of one value, or assigning a name (or a
//     field of one) that its enclosing function assigns outside it too are
//     refused;
//   - an operation's Hidden is true, false, a comparison (== or !=) of two
//     booleans or of two strings the scan resolves, a negation, or what a
//     bound parameter, a local or a constant holds (Arcane's SCIM
//     operations hide the unsupported ones with Hidden: summary == "");
//     anything else is refused, since it decides whether the route audit
//     looks for the operation in the OpenAPI document;
//   - a route's authorization comes from the permission argument of
//     RegisterWithPermission/RegisterSecured and from its Middlewares:
//     middleware.RequirePermission (a permission), RequireGlobalAdmin (a
//     global administrator) and RequireSudo (Arcane's agent token), written
//     inline, in a huma.Middlewares literal, through append or through a
//     local variable;
//   - an operation's conditional permissions are the value of its
//     Metadata's authz.MetaPermissionConditions key (a PermissionConditions
//     literal, a variable holding one, or a slices.Concat of those), and
//     an Echo table route's Conditions field: what its handler checks when a
//     value is set, declared at the registration (Arcane v3). A Metadata or
//     a condition the scan cannot read is refused;
//   - a route's credentials come from its Security, read as Arcane's
//     middleware reads it: none, or an empty alternative, is public;
//     BearerAuth takes a session, ApiKeyAuth a user API key or an
//     environment access token; an operation without one inherits the API's
//     (the Security assigned to a huma.DefaultConfig, which must be found
//     once); RegisterSecured uses handlerutil.DefaultOperationSecurity. A
//     Security it cannot read, or a scheme Arcane does not define, is
//     refused;
//   - an Echo route is a GET/POST/PUT/DELETE/PATCH/HEAD/OPTIONS/Any call, or
//     an Add(method, path, ...) whose method resolves, on a group: a
//     parameter (the /api group Arcane passes, so no prefix), the Echo
//     instance (echo.New, echo.NewWithConfig), or a Group call on one,
//     whose prefix and middlewares it adds; and each route of
//     middleware.RegisterEchoRoutes(group, routes, shared...) (Arcane v3),
//     the elements of the slice literals routes is built from (a function's
//     or method's, or a slices.Concat of those), with the shared
//     middlewares, the element's own and its Permission.
//     AuthMiddleware.WithAdminRequired().Add() means a global administrator,
//     any other AuthMiddleware Add() a signed-in user (both take every
//     credential), and middleware.RequireEchoPermission a permission. A path
//     built from a value the scan cannot resolve (a map key, a parameter)
//     keeps the value's name as a path variable ("/telemetry/{signal}"), and
//     a range over a slice literal (written in place, held by a local or a
//     package-level variable, or returned by a called function such as
//     proxiedRoutes) registers one route per element: a struct literal's
//     fields, or any other element as the range variable's value (a
//     []string of paths or methods). A Huma registration in such a range
//     is one operation per element the same way (the pprof operations of
//     Arcane v3.2.0, the SCIM /Me methods of v3.5.0); an element of an
//     Echo route table that is no struct literal is refused. The range
//     variable reads as the element only where Go reads that variable: in
//     the range's body, not under a declaration of its name in effect there
//     (p := "/x" + p, whose right side still reads the element; a
//     function literal's parameter or local), not in a function literal
//     written outside the range, and not in a local assigned before it. A
//     body that may change the variable (assigns it, increments it or takes
//     its address, anywhere in the body) binds no element: the name reads
//     as it would without the range, unresolved. An Echo method
//     call whose path starts with a slash on a receiver the scan cannot
//     follow to a group (a group a helper returns, a struct field,
//     echo.New()), an Add
//     whose method does not resolve, and a Match with a route path are
//     refused; with a URL (an HTTP client) or a permission as its third
//     argument (authz.PermissionMatcher.Add) it is no route;
//   - a middleware it does not know is recorded by name on the route
//     (Other), so a caller can refuse one it has not reviewed;
//   - an in-handler site is a call of Allows, AllowsAny, IsGlobalAdmin,
//     AccessibleEnvironmentIDs (the environments a caller holds a
//     permission in), ForwardedPermissions (what the environment proxy
//     hands an agent), a
//     require...Permission(s)Internal helper or a pkg/authz function that
//     takes a *PermissionSet, or a read of PermissionSet.Sudo, outside
//     pkg/authz; since Arcane v3.2.0 also the call of a checking helper
//     (helpers.go) with a permission its caller chooses, made directly or
//     through a function value whose signature is that of a helper used as
//     a value (funcvalues.go): a function-typed struct field or parameter,
//     of a function type or a named one (type accessFn func(...) error),
//     or a local assigned a helper's method value, a function-typed field
//     or such a parameter, through other locals, parentheses and
//     conversions to a function type (ImageService's CheckImageAccess
//     handed to the image attestations handler); and a check made in a
//     function literal a package-level variable holds;
//   - a checking helper used as a value is followed only into a local, a
//     keyed field of a literal of a struct declared in the backend
//     outside pkg/authz whose type is of a helper's signature, an
//     assignment to a field whose every declaration is function-typed (one
//     of a helper's signature, in the backend outside pkg/authz), or a
//     call argument whose parameter is of a helper's signature and not
//     variadic in every declaration the call may resolve to (a function, a
//     method of that name, a function-typed field or parameter, a function
//     literal), where no function, method or field of that name is
//     declared in pkg/authz or a module beside the backend (escapes.go). A
//     call through a field of a helper's signature is read as a call of the
//     helper even when a method of that name exists too. Anywhere else a
//     helper value is refused: returned, an element of a map, slice or
//     channel, a package-level variable, a variadic parameter, a parameter
//     of another type (any, a type parameter), a parameter, method or
//     struct of pkg/authz or of a module beside the backend, a pointer, a
//     method of a named function type called on it, a method expression.
//     A function or method of pkg/authz or of a module beside the backend
//     that takes a parameter of a helper's signature is refused when it is
//     used as a value (a field or parameter holding it would hand it a
//     helper where the scan looks for no check). A check (a PermissionSet
//     method, a require...Internal helper, a pkg/authz function taking a
//     *PermissionSet) used other than in a call is refused too, and so is
//     a dot import of a backend package (the scan resolves a bare name to
//     the file's own package).
//
// Not looked at: Echo's Static, File and RouteNotFound (Arcane's only use
// at v2.17.3 is RouteNotFound, its 404 for unknown API paths),
// registrations made through reflection or a function value, and reads of
// PermissionSet.Global or PerEnv.
//
// Known limits: the field assignments made to an operation a local holds
// count whatever the branch they sit in (op.Hidden = true inside an if is
// read as Hidden), and a function literal that builds an operation and is
// handed to another function as a value is followed nowhere (the function
// that calls it refuses the call when the scan reads it, or registers
// nothing the scan sees when it is a function value itself). A local is
// known by its name across its function: its value is the last assignment
// to that name before the read, in whatever block or function literal of
// the function it sits (a range variable excepted, read by Go's scopes as
// above), and of two ranges over a variable of the same name only the
// last binds elements (a registration in the other reads the name
// unresolved). An
// in-handler site is matched to the note or review that
// answers it by file and line (cmd/gen_permissions), so a permission
// changed in place on a line already cited (PermImagesRead turned into
// PermImagesDelete at the same position) still agrees; an edit of a cited
// line is left to the release sync's review of the diff of the cited
// lines. The scan has no types, so methods and struct fields are known by
// name. A method whose name another method of the backend shares is no
// helper: a check it makes itself (ps.Allows(perm, ...)) is a site where
// it is made, but a helper it hands a permission it receives to is cited
// nowhere, and its callers are no sites (Arcane v3.2.0's volume backup
// handler's requireBackupAccess, whose own Allows is cited, hands its
// perm to checkVolumeAccess). A check method whose name is also a struct
// field's (IsGlobalAdmin) is not refused when used as a value. A function
// of a package outside the checkout that takes a helper's signature, held
// by a function-typed field or parameter and given a helper there, is not
// seen: the scan reads no declaration of it. A call through a field or a
// value of a helper's signature is read as a call of every helper of that
// signature (more sites to review): using a new helper as a value can
// make an older call through an unrelated field of the same signature a
// site, and a field named like a method makes that method's calls sites. A function literal that hands
// its own parameter to a check is a site where it is written, and its
// callers are not followed: once that site is reviewed, a new call of the
// literal is not caught.
//
// Strings are resolved through constants (package-level, across packages by
// import path), concatenation (x += y read as x = x + y), net/http's Method
// constants, strings.ToLower of a string the scan resolves (the plugin-http
// operations of Arcane v3.5.0; no other call) and the bindings above. The
// permissions the source lists in place for a built-in role
// (Result.RoleLists, roles.go) are read from a []string literal in an entry
// keyed by the role's BuiltInRole* constant. Files ending in _test.go are skipped, files behind build tags
// (buildables, playwright) are read like the rest.
package arcanescan
