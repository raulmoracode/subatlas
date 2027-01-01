# Architecture

Subatlas is a single Go module (`github.com/raulmoracode/subatlas`) with a small CLI entry point and internal packages that isolate domain rules, DNS/discovery, persistence, and HTML rendering.

## Package layout

```text
main.go                  CLI flags, input collection, orchestration, exit codes
internal/domain/         normalization, IDN conversion, validation, safe folder names
internal/dns/            Resolver interface, net.Resolver adapter, wildcard detection
internal/sources/        crt.sh HTTP client and JSON parsing
internal/wordlist/       embedded wordlist and custom wordlist parsing
internal/scan/           worker pool, rate limiting, timeout, dedupe, sorting, filtering
internal/storage/        paths, folder reset, Desktop resolution, shortcuts
internal/report/         self-contained HTML generation
main_test.go             offline CLI input/validation tests
```

## Execution flow

1. `main` builds a context cancelled by `os.Interrupt` and calls `run` with stdin/stdout/stderr and whether stdin is a terminal.
2. `run` parses flags, gathers raw domains from arguments, `-l`, and piped stdin, then normalizes and deduplicates all of them with `domain.Normalize`. Any invalid domain aborts the run before filesystem writes. Folder names are derived with `domain.FolderName`.
3. It loads the custom or embedded wordlist, resolves the base folder and Desktop directory through `storage.Environment`, and creates the base folder.
4. `scan.Scanner` receives the resolver, optional passive source, wordlist, concurrency, rate limit, and DNS timeout.
5. For each domain, `ScanDomain`:
   - probes random labels to detect wildcard DNS;
   - fetches crt.sh names (failures become warnings, not fatal errors);
   - merges active and passive candidates and sources;
   - resolves candidates through a bounded worker pool with a global token-bucket rate limiter and per-query timeout;
   - drops wildcard-matching answers and unresolved active candidates, then sorts names/IPs/sources.
6. For each result, `storage.ResetDomainDir` validates the domain folder as a single safe path component, removes and recreates that child directory under the base folder, and `report.WriteFile` renders and truncates/overwrites `subatlas.html` inside it.
7. After all domains, `storage.EnsureShortcut` creates or updates the Desktop shortcut. The final summary prints each generated HTML path and the shortcut target. Routine scan progress is suppressed in the CLI; only the introduced domain, found count, actionable stderr warnings, and summary are printed.

## Testability and isolation

- DNS is behind `dns.Resolver`, so scan and wildcard tests use deterministic fakes with no network.
- crt.sh parsing is pure and tested with fixtures; HTTP tests use `httptest`.
- `scan.PassiveSource` isolates the scanner from HTTP details.
- `storage.Environment` injects OS, home directory, environment access, file reads, and stat calls for path tests.
- `storage.ShortcutOptions.WindowsShortcut` injects `.lnk` creation so macOS/Linux tests never launch PowerShell.
- `report.Render` takes plain structs and uses `html/template` contextual auto-escaping.

## Safety invariants

- A domain is validated before any folder is created, removed, or overwritten.
- Folder reset only touches `<base>/<single safe component>`; traversal, separators, empty names, and paths escaping the base are rejected.
- A symlink at the domain folder path is removed as a link rather than followed; existing non-symlink user data at the shortcut path is never deleted.
- No browser or viewer is launched by the application. On Windows only PowerShell is invoked to write the shortcut `.lnk`.
- The HTML report contains only inline JavaScript for clipboard copy and no external resources.
