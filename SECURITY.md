# Security Policy

## Supported versions

This project has not published a release yet. Security fixes target the `main` branch.

## Reporting a vulnerability

Do not open a public issue with exploit details, credentials, personal data, or internal hostnames.

Report vulnerabilities privately to the maintainer, [@raulmoracode](https://github.com/raulmoracode), through GitHub. If GitHub private vulnerability reporting is available on this repository, use the **Security → Report a vulnerability** flow. Otherwise, contact `@raulmoracode` privately on GitHub to agree on a private channel before sharing details.

Please include:

- the affected commit or version,
- a short description of the impact,
- reproduction steps or a proof of concept that does not affect third parties,
- any suggested mitigation.

## Scope

Relevant areas include:

- domain normalization and path/traversal safety in domain folder reset,
- HTML escaping in generated reports,
- shortcut creation and Desktop path resolution,
- unsafe handling of untrusted input from arguments, files, stdin, or crt.sh responses,
- denial of service caused by unbounded concurrency or memory growth.
