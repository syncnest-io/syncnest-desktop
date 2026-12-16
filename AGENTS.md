# SyncNest Desktop Agent Guide

## Scope

These instructions apply to the entire repository. SyncNest is a Wails v3
desktop application with a Go backend and a React/TypeScript frontend. The
implemented product scope is local folder management, indexing, filesystem
watching, remote synchronization, and application updates.

Remote synchronization is driven entirely by the Go backend. The backend
consumes the server entry change log by cursor (`created`/`updated`/`moved`/
`deleted`), applies remote changes to the local index and files, reconciles
pending local changes one directory at a time, and runs on a background loop
(`internal/drive/service/autosync.go`). The frontend must never scan the tree
itself: it only toggles sync, listens for the `syncnest:auto-sync-status`
event, and renders the reported status and progress.

## Repository Map

- `main.go`: creates the Wails application, registers services, and configures
  the desktop window.
- `internal/auth/`, `internal/drive/`, `internal/update/`: backend modules.
  Only SQLite persistence is placed in a `dao` package; small modules stay flat.
- `internal/drive/dao.go`, `internal/drive/service.go`: drive contracts. Concrete
  implementations live in the matching `dao/` and `service/` subpackages.
- `internal/transport/`: Wails-facing adapters and response-model conversions.
  The drive service is registered with Wails through this boundary.
- `pkg/db/`: shared GORM helpers copied from the server, plus the desktop
  pure-Go SQLite connection factory.
- `proto/`: project-owned protocol directory. `proto/syncnest/` is the
  `syncnest-proto` Git submodule containing shared schemas. Change shared
  schemas in that repository, then update the submodule commit.
- `frontend/src/`: hand-written React/TypeScript UI.
- `frontend/public/style.css`: application styling.
- `frontend/bindings/`: generated Wails TypeScript bindings. Do not edit these
  files by hand.
- `build/Taskfile.yml`: shared build, frontend, binding, and server tasks.
- `build/<platform>/Taskfile.yml`: platform-specific build and packaging tasks.
- `build/config.yml`: Wails development and product metadata configuration.
- `Taskfile.yml`: public task entry points and platform dispatch.

## Code Organization

### General

- Organize code by product capability first, then by technical role inside that
  capability. Add behavior to the owning module instead of creating generic
  top-level `utils`, `helpers`, or `common` packages.
- Keep dependencies directed toward contracts and domain models. Composition
  belongs in `main.go`; leaf packages must not import the application entry
  point or depend on concrete implementations that are assembled there.
- Keep exported APIs intentionally small. Prefer unexported types and functions
  until another package has a concrete need for them, and do not introduce an
  interface only to wrap a single implementation without a testing or boundary
  requirement.
- Put cross-module code in `pkg/` only when it is genuinely reusable and does
  not depend on `internal/` packages. Code used by one module stays in that
  module.
- Keep generated files separate from hand-written code. Change the source
  schema or exported contract and regenerate the output; never patch generated
  output to implement behavior.

### Backend

- Each backend capability lives under `internal/<module>/`. Keep small modules
  flat; create subpackages only when they establish a real boundary or contain
  enough cohesive code to justify one.
- Define module contracts at the module root. Concrete persistence and service
  implementations belong in `dao/` and `service/` subpackages and depend on
  those contracts, not the reverse.
- Keep database queries and GORM models in the owning `dao/` package. Keep
  filesystem operations, watcher coordination, and use-case orchestration in
  the owning service package. A DAO must not call Wails or contain UI response
  shaping.
- Keep Wails adapters thin in `internal/transport/`: validate and translate the
  external request/response shape, then delegate business behavior to module
  services. Do not move filesystem or persistence rules into the transport
  layer.
- Keep models with the module that owns their meaning. Share a model across
  modules only through an explicit module contract; use transport-specific
  response models when the Wails-facing shape differs.
- Use Go filename suffixes such as `_darwin.go`, `_windows.go`, and `_other.go`
  for platform-specific behavior, with the common contract in a platform-neutral
  file.

### Frontend

- Keep `App.tsx` focused on application composition and top-level state. As a
  UI area grows, move its components, hooks, and local types into a cohesive
  feature directory under `frontend/src/` rather than growing one monolithic
  file or creating type-based global folders prematurely.
- Keep reusable presentation components separate from feature-specific
  components. State and behavior used by only one feature stay colocated with
  that feature.
- Treat `frontend/bindings/` as the backend integration boundary. Import its
  generated services and models directly, and keep any UI-specific conversion
  close to the consuming feature.
- Keep global application styling in `frontend/public/style.css` while the UI
  remains small. If styles are split later, colocate feature-specific styles
  and preserve the existing global tokens and interaction conventions.

### Tests

- Place Go tests beside the code they exercise using `_test.go`. Prefer
  package-level tests for exported behavior and focused internal tests when
  unexported state or failure paths require them.
- Keep fixtures under `testdata/` at the narrowest useful scope. Tests must
  create mutable filesystem and database state in `t.TempDir()` rather than in
  checked-in fixture directories.
- Mirror structural changes in tests: when behavior crosses service, DAO, and
  transport boundaries, cover the contract at each boundary that can fail
  independently.

## Toolchain

- Go 1.26 or newer
- Node.js 20 or newer
- Wails v3 CLI (`wails3`)
- npm is the default frontend package manager; honor `PACKAGE_MANAGER` when a
  task explicitly selects another supported runner.

Install frontend dependencies with:

```bash
cd frontend && npm install
```

Run the desktop application in development mode with:

```bash
wails3 task dev
```

Development data is isolated under `testdata/dev` through
`SYNCNEST_DATA_DIR`. Do not run `wails3 task dev:reset` unless the user
explicitly asks to delete that development data.

## Change Boundaries

- Keep filesystem access inside a folder the user has registered. Resolve and
  validate paths, including symlinks, before read, move, copy, rename, or
  delete operations.
- Preserve the distinction between removing a registered folder and deleting
  files from disk. `RemoveFolder` must not delete user files.
- Treat file operations and SQLite index updates as one behavioral contract.
  Add or update tests for both success and failure paths, especially name
  conflicts and paths outside registered roots.
- Keep user-facing UI and service errors in Simplified Chinese unless the
  surrounding surface already uses another language.
- Do not silently weaken updater integrity checks. Release downloads require a
  valid `SHA256SUMS` entry.
- Do not hand-edit `frontend/bindings`. After changing an exported Go service
  method or model, regenerate bindings with:

```bash
wails3 task common:generate:bindings
```

- Do not hand-edit `pkg/proto`. After updating the `proto/syncnest` submodule,
  regenerate the Go and ConnectRPC bindings with `buf generate`.

- `wails3 task common:update:build-assets` can overwrite generated platform
  assets. Run it only when `build/config.yml` product metadata or file
  associations change, and review every resulting diff.
- Keep platform-specific commands in their platform Taskfile. macOS system
  tools whose behavior matters should use stable system paths when a Homebrew
  executable can shadow them (for example `/usr/bin/xattr`).

## Coding Conventions

### Go

- Format changed Go files with `gofmt`.
- Wrap errors with operation context using `%w`; use direct validation errors
  for messages intended for the UI.
- Keep SQLite persistence in `internal/drive/dao` and access it through GORM.
  Define one module-root DAO contract and one concrete `db.BaseDAO`
  implementation per table. Implementation packages depend on those contracts.
  Do not introduce DAO layers for keyring, RPC clients, updater providers, or
  modules without a database.
- Keep module models inside their owning module. Put Wails response models and
  conversions in `internal/transport` when the external shape differs. Register
  the adapted service with Wails instead of its module implementation.
- Guard shared store and watcher state consistently with the existing mutex
  and shutdown patterns.
- Use `t.TempDir()` and explicit data paths in tests. Never let tests read or
  write the production user configuration directory.

### React and TypeScript

- Keep TypeScript strict-mode compatible and avoid adding `any` when a Wails
  model or a local type can express the value.
- Import service methods and models from generated bindings rather than
  duplicating backend contracts.
- Use the existing `lucide-react` icon set and preserve the current Chinese
  desktop-file-manager interaction model.
- Keep persistent UI preferences namespaced under `syncnest.*`.
- There is currently no frontend test runner. For frontend changes, the
  production TypeScript/Vite build is the required automated check.

## Verification

Run checks proportional to the changed surface. The baseline full verification
is:

```bash
gofmt -w <changed-go-files>
go test ./...
cd frontend && npm run build
```

For Go-only changes, `go test ./...` is normally sufficient. For frontend-only
changes, run `cd frontend && npm run build`. For Taskfile changes, also verify
that Wails can render the affected task without executing it:

```bash
wails3 task <task-name> -dry
```

For platform packaging or signing changes, test on the target operating system
when available and state clearly when only a dry run was possible. Do not open
the built GUI or start a long-running development server solely as a build
check unless the task requires runtime verification.

## Completion Checklist

- Review `git diff` and preserve unrelated user changes.
- Confirm generated files changed only when their source contract changed.
- Run the relevant Go tests and/or frontend production build.
- For filesystem behavior, cover invalid roots, symlinks, conflicts, and the
  no-partial-mutation guarantee.
- Report any platform or runtime verification that could not be performed.
