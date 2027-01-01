# Changelog

All notable changes to this project are documented in this file.

## [Unreleased]

### Added

- Credit link (`subatlas by raulmoracode`) above the domain and English labels in the HTML report.
- Copy-to-clipboard buttons for the subdomain name and each resolved IP in HTML report cards.
- Cross-platform `subatlas` CLI for active and passive subdomain discovery.
- Input from arguments, `-l` file, and piped stdin with IDN normalization, validation, and deduplication.
- Embedded wordlist plus `-w` custom wordlist support.
- Passive Certificate Transparency lookup via crt.sh with `-passive=false` opt-out and non-fatal failure handling.
- Wildcard DNS detection and filtering.
- Configurable concurrency, rate limit, DNS timeout, and Ctrl+C cancellation.
- Self-contained HTML card report at `<base>/<domain>/subatlas.html` with full domain-folder overwrite.
- Desktop shortcut creation/update for Windows, macOS, and Linux.
- Offline unit tests using fake resolvers, crt.sh fixtures, and simulated filesystem environments.

### Changed

- Make CLI output silent by default and English-only, keeping actionable warnings/errors and a concise summary.
