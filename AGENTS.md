# AGENTS.md

## Project

`subatlas` is a cross-platform Go CLI that discovers subdomains and writes a self-contained HTML report per domain. Module: `github.com/raulmoracode/subatlas`. See [README.md](README.md) for behavior and [ARCHITECTURE.md](ARCHITECTURE.md) for package boundaries and safety invariants.

## Commands

```sh
go test ./...
go vet ./...
gofmt -l .
CGO_ENABLED=0 go build .
```

Cross-compile checks must cover `windows`, `darwin`, and `linux` on `amd64` and `arm64`:

```sh
CGO_ENABLED=0 GOOS=<os> GOARCH=<arch> go build -o /tmp/subatlas-check .
```

Run `go test ./...` and `go vet ./...` before claiming a change is finished. Tests must remain offline: no live DNS, no live crt.sh, no real Desktop or home directory dependency.

## Boundaries

- `internal/domain`: normalization, IDN/punycode, validation, safe folder names.
- `internal/dns`: `Resolver` interface, `net.Resolver` adapter, wildcard probing/filtering.
- `internal/sources`: crt.sh client and parser.
- `internal/wordlist`: embedded list and custom list parser.
- `internal/scan`: worker pool, rate limiting, timeouts, dedupe, sorting, source merging.
- `internal/storage`: base/Desktop path resolution, domain folder reset, shortcuts.
- `internal/report`: self-contained HTML rendering.
- `main.go`: flags, input collection, orchestration, terminal output, exit codes.

## Rules

- Validate and normalize every domain before creating, removing, or overwriting files.
- `ResetDomainDir` may only touch `<base>/<single safe component>`; never follow a symlink out of the base folder.
- Never open a browser or viewer. Windows shortcut creation is the only helper process allowed.
- Keep HTML self-contained (embedded CSS, inline JavaScript for clipboard copy only, no external assets) and escape all inserted values with `html/template`.
- Keep DNS discovery offline-testable through injectable resolvers/sources and keep OS behavior injectable in storage.
- Do not add dependencies without justification; the intended set is the standard library plus `golang.org/x/net` and `golang.org/x/time/rate`.
- Do not invent a license, release version, owner handle, or security contact. See [SECURITY.md](SECURITY.md) and [CONTRIBUTING.md](CONTRIBUTING.md).
- Git workflow: issue → `<prefix>/<number>-<slug>` branch from `main` → Conventional Commit → PR with `Closes #N`. All issues, PRs, commits, and branch names are in English. Never commit directly to `main`.
- One focused logical change per PR; no drive-by refactors or dependency bumps.
