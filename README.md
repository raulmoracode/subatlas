# Subatlas

`subatlas` is a cross-platform command-line tool written in Go. It takes one or more domains, discovers subdomains using an active wordlist and passive Certificate Transparency data, and generates one self-contained HTML report per domain.

> **Authorization notice:** only scan domains you own or have explicit permission to test. The default concurrency and rate limit are deliberately conservative.

## Requirements

- Go 1.27.5 or newer.
- No CGO required; builds are static with `CGO_ENABLED=0`.

## Installation

Install the latest version from the public Go module:

```sh
go install github.com/raulmoracode/subatlas@latest
```

Go installs the binary into `$(go env GOPATH)/bin` (or `$GOBIN` when set). Add that directory to your `PATH` if needed:

```sh
export PATH="$(go env GOPATH)/bin:$PATH"
```

On Windows the binary is `subatlas.exe` in the `bin` directory under `go env GOPATH` (or `GOBIN`); add that directory to `PATH`.

Prebuilt release binaries are not published yet; use `go install` or build from source below.

## Updating

Re-run the install command to replace the binary with the latest version:

```sh
go install github.com/raulmoracode/subatlas@latest
```

If you built from source, update the checkout and rebuild:

```sh
git pull --ff-only
CGO_ENABLED=0 go build -o subatlas .
```

Existing generated reports are not modified by an update; re-run `subatlas` for a domain to regenerate its report.

## Uninstalling

Remove the installed binary:

```sh
# macOS / Linux (use $GOBIN/subatlas if GOBIN is set)
rm "$(go env GOPATH)/bin/subatlas"
```

```powershell
# Windows PowerShell (use $env:GOBIN\subatlas.exe if GOBIN is set)
Remove-Item "$(go env GOPATH)\bin\subatlas.exe"
```

Remove a source build in the repository checkout:

```sh
rm -f ./subatlas
```

```powershell
Remove-Item .\subatlas.exe
```

Generated data is kept until you remove it. If you used the default output folder:

```sh
# macOS / Linux
rm -rf "$HOME/subatlas"
rm -f "$HOME/Desktop/subatlas"
```

```powershell
# Windows PowerShell
Remove-Item -Recurse -Force "$HOME\subatlas"
Remove-Item "$HOME\Desktop\subatlas.lnk"
```

If `-out` was used, remove that custom base folder instead of `~/subatlas`. On Windows the Desktop shortcut may live under a OneDrive Desktop folder.

## Build

```sh
CGO_ENABLED=0 go build -o subatlas .
```

Cross-compile examples:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o dist/subatlas-linux-amd64 .
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o dist/subatlas-darwin-arm64 .
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o dist/subatlas-windows-amd64.exe .
```

## Usage

```sh
subatlas example.com example.org
subatlas -l dominios.txt
cat dominios.txt | subatlas
subatlas -passive=false -concurrency 4 -rate 4 -timeout 5s example.com
```

Domains can be passed as positional arguments, read from a file with `-l`, and/or read from stdin when stdin is piped. Lists accept one or more whitespace-separated domains per line; blank lines and lines starting with `#` are ignored.

Every domain is trimmed, lowercased, stripped of a trailing dot, converted from IDN to punycode, validated strictly, and deduplicated before any scan or filesystem write happens. An invalid domain prints a clear error, exits with a non-zero code, and creates no folders.

### Flags

| Flag | Default | Description |
| --- | --- | --- |
| `-l <file>` | — | Read domains from a file. Use `-l -` to read the list from stdin. |
| `-w <file>` | — | Use a custom wordlist for active discovery instead of the embedded wordlist. |
| `-out <path>` | `<home>/subatlas` | Change the base output folder. A leading `~/` is expanded to the home folder. |
| `-passive` | `true` | Query crt.sh Certificate Transparency data. Use `-passive=false` to disable it. |
| `-concurrency <n>` | `5` | Number of concurrent DNS workers. Must be greater than 0. |
| `-rate <n>` | `5` | Global DNS queries per second. Must be greater than 0. |
| `-timeout <duration>` | `4s` | Timeout per DNS query, for example `2s` or `500ms`. |
| `-h`, `--help` | — | Show usage and exit. |

By default the CLI is quiet and prints only the introduced domain, the number of subdomains found, and the final summary:

```text
domain introduced: example.com
found 149 subdomains
Summary:
  example.com: 149 subdomain(s) -> /home/user/subatlas/example.com/subatlas.html
  Total: 1 domain(s), 149 subdomain(s)
  Shortcut: /home/user/Desktop/subatlas -> /home/user/subatlas
```

Routine scan phases and per-candidate progress are not printed. Actionable warnings and errors go to stderr. The authorization notice is shown by `--help` and in this README. Pressing Ctrl+C cancels pending DNS work cleanly.

## Output

By default, results are written to the user's home folder:

```text
~/subatlas/
├── example.com/
│   └── subatlas.html
└── example.org/
    └── subatlas.html
```

- On Windows the base path is `C:\Users\<user>\subatlas`.
- On macOS and Linux it is `~/subatlas`.
- `-out <path>` changes the base folder.
- The base folder is created if missing and reused if it already exists.
- Each domain gets its own subfolder named after the normalized domain. Windows-reserved device names (such as `con` or `nul`) are prefixed with `_` so the folder can be created on every platform.
- **Re-running for a domain removes and recreates its domain folder**, so stale files from the previous run are gone and `subatlas.html` is regenerated.
- The program never opens a browser or any other viewer. It only writes files and prints paths.

### Desktop shortcut

`subatlas` creates or updates a shortcut named `subatlas` on the real Desktop, pointing to the active base folder:

- **Windows:** `Desktop\subatlas.lnk`, created through PowerShell and `WScript.Shell`. The Desktop path is resolved from `%OneDrive%\Desktop` (and OneDrive consumer/commercial variants) first, then `%USERPROFILE%\Desktop`, then the home folder fallback.
- **macOS:** symlink `~/Desktop/subatlas` pointing to the base folder.
- **Linux:** symlink `~/Desktop/subatlas` pointing to the base folder. The Desktop directory is resolved from `XDG_DESKTOP_DIR` in `user-dirs.dirs` when available, otherwise `~/Desktop`.

An existing symlink is reused or updated if it points elsewhere. A non-symlink file or directory at `Desktop/subatlas` is not deleted; the program reports an error instead.

## Discovery

For each domain, two sources are combined:

1. **Active discovery (`wordlist`):** the embedded wordlist (or the `-w` file) supplies relative labels such as `www` or `api`. Each candidate is queried for A/AAAA records. Active candidates without a DNS answer are discarded.
2. **Passive discovery (`crt.sh`):** Certificate Transparency entries are fetched from `https://crt.sh/?q=%25.<domain>&output=json`. Names are normalized, filtered to the target domain, deduplicated, and resolved for A/AAAA records. A passive name that does not resolve is still kept and shown as "No DNS resolution".

Wildcard DNS is detected first by probing random labels under the base domain. Resolved candidate IPs that match the wildcard response are filtered out to avoid false positives; if a candidate has both wildcard and non-wildcard IPs, only the non-wildcard IPs are kept.

If crt.sh fails or times out, the warning is reported and active discovery continues. Results per domain are unique and sorted by subdomain name; each result carries sorted, deduplicated IP addresses and sorted source names.

### Limitations

- Certificate Transparency plus a wordlist is never exhaustive.
- Wildcard filtering can hide real subdomains that share the same wildcard IPs.
- The HTML report assumes `https://` for every subdomain link.
- A `.desktop` launcher on some Linux desktops requires "Allow launching"; Subatlas uses a symlink to the base folder.
- macOS Finder may display the symlink as an alias-like item rather than a Finder alias.

## HTML report

Each `<base>/<domain>/subatlas.html` is fully self-contained: embedded CSS, inline JavaScript for clipboard copy, no external assets, and it works offline. It renders a responsive grid of cards. Each card:

- is a single link to `https://<subdomain>` with `target="_blank"` and `rel="noopener noreferrer"`,
- shows the subdomain name, resolved IP(s), and source(s),
- has copy buttons for the subdomain name and each resolved IP,
- escapes all inserted text with contextual HTML escaping.

The report includes a `subatlas by raulmoracode` button linking to the repository, with embedded CSS and no JavaScript or external assets.

## Development

```sh
go test ./...
go vet ./...
CGO_ENABLED=0 go build .
```

Tests are offline and use a fake DNS resolver, an `httptest` server for crt.sh, fixtures, and simulated filesystem/home/Desktop environments. See [ARCHITECTURE.md](ARCHITECTURE.md), [CONTRIBUTING.md](CONTRIBUTING.md), and [SECURITY.md](SECURITY.md).

## License

No license has been selected for this repository yet. See [CONTRIBUTING.md](CONTRIBUTING.md) for contribution rules until a license is added.
