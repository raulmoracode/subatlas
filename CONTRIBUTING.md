# Contributing

## Workflow

1. Open or reuse a GitHub issue describing the change. Issue titles use a Conventional Commit prefix such as `feat:`, `fix:`, or `docs:`.
2. Create a branch from an up-to-date `main` named `<prefix>/<issue-number>-<short-slug>`, for example `feat/12-custom-wordlist`.
3. Keep one focused logical change per branch and pull request. Do not mix unrelated refactors, formatting sweeps, or dependency updates.
4. Commit with a Conventional Commit subject that keeps the same prefix as the branch, for example `feat: add custom wordlist flag`.
5. Open a pull request against `main` with `Closes #<issue-number>` in the body.
6. Do not commit directly to `main` and do not merge your own pull request without maintainer authorization.

All issues, pull requests, commit messages, and branch names are written in English.

## Local checks

Run these before opening a pull request:

```sh
gofmt -w .
go test ./...
go vet ./...
CGO_ENABLED=0 go build .
```

Cross-compilation smoke checks:

```sh
for os in windows darwin linux; do
  for arch in amd64 arm64; do
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -o /dev/null .
  done
done
```

(On Windows with PowerShell, build to a temporary file per target instead of `/dev/null`.)

## Code expectations

- Keep the code idiomatic and formatted with `gofmt`.
- Keep network access and OS behavior behind injectable interfaces so tests stay offline and deterministic.
- Never add tests that depend on live DNS, crt.sh, the real Desktop, or the user's home directory.
- Preserve the safety invariants in [ARCHITECTURE.md](ARCHITECTURE.md): validate domains before filesystem writes, never delete outside the base folder, never launch a browser, and keep the HTML self-contained with escaped values.
- Add or update tests for behavior changes. Update README and ARCHITECTURE when flags, defaults, output layout, or contracts change.
- Keep dependencies minimal; prefer the standard library unless a dependency is clearly justified.

## Documentation

- [README.md](README.md): usage, flags, output, limitations.
- [ARCHITECTURE.md](ARCHITECTURE.md): package layout, flow, invariants.
- [SECURITY.md](SECURITY.md): vulnerability disclosure.
- [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md): community expectations.

## License

This repository does not have a selected license yet. Do not assume a license for redistribution or reuse.
