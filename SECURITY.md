# Security policy

## Supported versions

Only the latest release gets security fixes. The `latest` image is also
rebuilt weekly to pick up fixes in Go and the base image, so pulling it
regularly is enough to stay current.

| Version | Supported |
|---|---|
| 1.x (latest) | Yes |
| < 1.0 | No |

## Reporting a vulnerability

Please report vulnerabilities privately through GitHub:
**Security → Report a vulnerability** on
<https://github.com/spikethedragon40k/tldr-docker/security/advisories/new>.
Do not open a public issue.

Include what you can: the version or image digest, the configuration, steps
to reproduce and the impact you expect. You should get an answer within a
week. Once a fix is released, the advisory is published with credit to you,
unless you prefer otherwise.

Problems in the page content itself belong to
[tldr-pages](https://github.com/tldr-pages/tldr); problems in Go or a
dependency to their own projects. If you are unsure, report here.

## Scope

In scope: anything that lets a client of the HTTP or SSH interface do more
than read pages, read other users' data, run code, escape the container's
restrictions, inject terminal escape sequences or HTML through page content
or input, bypass `TLDR_SSH_AUTH=keys`, make the updater accept unverified
pages, or exhaust the server despite its limits.

Out of scope: TLS (terminate it in a reverse proxy), denial of service by
sheer traffic volume beyond the documented limits, and findings that need
the container to run without the recommended restrictions
(`--read-only`, `--cap-drop ALL`).

## Hardening in place

See [Security in the README](README.md#security): distroless non-root image,
read-only root filesystem, signed images with SBOM and provenance, strict
HTTP headers, an SSH server with no shell or forwarding, rate and connection
limits, and fuzz tests for every input parser.
