# tldr-docker

A self-hostable Docker image for [tldr-pages](https://github.com/tldr-pages/tldr):
one small, always-running service that answers tldr lookups from `curl`, from a
browser, over a JSON API and over `ssh`. It works fully offline, because the
pages are baked into the image, and keeps them up to date when it can reach
the internet.

```console
$ docker run -d -p 8080:8080 -p 2222:2222 -v tldr-data:/data \
    --read-only --cap-drop ALL ghcr.io/spikethedragon40k/tldr-docker
$ curl localhost:8080/tar
$ ssh -p 2222 localhost tar
```

![Interactive browser over SSH](docs/media/tui.gif)

| Web, light | Web, dark | Fill in placeholders |
|---|---|---|
| ![tar page, light theme](docs/media/web-page-light.jpg) | ![tar page, dark theme](docs/media/web-page-dark.jpg) | ![placeholders filled in](docs/media/web-placeholders.jpg) |

## Usage

| Request | Result |
|---|---|
| `curl host:8080/tar` | Colored page for `tar` (best platform) |
| `curl host:8080/linux/tar` | Page for a specific platform |
| `curl host:8080/tar?lang=it` | Page in another language (falls back to English) |
| `curl host:8080/search?q=archive` | Search commands |
| `curl host:8080/random` | A random page |
| `curl host:8080/` | Usage help |

Browsers get server-rendered HTML on the same URLs. Clients that ask for
`text/html` get HTML; everything else gets text. Query options:

- `lang=<code>`: language (`en`, `it`, `pt_BR`, …)
- `platform=<name>`: preferred platform (`common`, `linux`, `osx`, `windows`, …)
- `nocolor` / `color`: disable or force ANSI colors (on by default for curl, wget, HTTPie and xh)
- `plain` / `html`: force text or HTML

### Web GUI

Open `http://host:8080/` in a browser. Every page is server-rendered and
works without JavaScript; with JavaScript you also get:

- **Instant search** as you type (fuzzy, name matches first), with
  <kbd>↑</kbd> <kbd>↓</kbd> <kbd>Enter</kbd> to navigate and <kbd>Esc</kbd> to clear.
- **Placeholder fill-in**: type a value once and it replaces that
  placeholder in every command on the page; copying uses your values.
- **Copy buttons** on every command (also on plain-HTTP intranets).
- **Theme switch** (light / auto / dark) and **language switch** remembered
  in the browser. One switch changes both the page content and the
  interface; untranslated pages fall back to English with a notice.
- **Recently viewed** pages on the home page.
- **Shortcuts**: <kbd>/</kbd> search, <kbd>p</kbd> next platform,
  <kbd>c</kbd> copy the first command.

On the first visit the language follows the browser (`Accept-Language`).
`?lang=`, `?platform=` and `?theme=` work in every URL. Nothing is stored on
the server and no cookies are set: preferences live in your browser's
`localStorage`.

The interface is available in English and Italian; add a language by
copying [`web/i18n/en.json`](web/i18n/en.json) to `web/i18n/<lang>.json`.

Shell alias:

```sh
tldr() { curl -fsS "localhost:8080/$1${2:+?lang=$2}"; }
```

### SSH

```console
$ ssh -p 2222 host tar                # show a page
$ ssh -p 2222 host git commit         # multi-word commands
$ ssh -p 2222 host tar -p osx -L it   # platform and language
$ ssh -p 2222 host -- -s archive      # search
$ ssh -p 2222 host -- -r              # random page
$ ssh -p 2222 host -- -v              # server and pages versions
$ ssh -p 2222 host                    # interactive browser
$ ssh -p 2222 host help               # usage (or: ssh -p 2222 host -- --help)
```

> **Options before the command need `--`.** Your ssh client reads options
> even after the host name, so `ssh host --help` or `ssh host -s archive`
> fails with `unknown option` before reaching the server. Write
> `ssh host -- --help` (or `ssh host help`). Options after a command name
> need nothing: `ssh host tar -p osx`.

#### Interactive browser

`ssh -p 2222 host` with no command opens a terminal browser: type to search,
with live results on the left and a preview of the selected page on the
right (one pane at a time on terminals narrower than 80 columns).

| Key | Action |
|---|---|
| type | Search commands |
| <kbd>↑</kbd> <kbd>↓</kbd> (<kbd>j</kbd> <kbd>k</kbd> outside the search box) | Move |
| <kbd>Enter</kbd> | Open the page full screen |
| <kbd>Esc</kbd> | Clear the search, or go back |
| <kbd>/</kbd> | Focus the search box |
| <kbd>1</kbd>–<kbd>9</kbd> | Open a "See also" page |
| <kbd>g</kbd> <kbd>G</kbd> | Top / bottom of a page |
| <kbd>Tab</kbd> | Cycle platform (on a page: only the platforms it exists on) |
| <kbd>Ctrl</kbd>+<kbd>L</kbd> | Choose a language this page is available in (shown by native name) |
| <kbd>r</kbd> | Random page |
| <kbd>?</kbd> | Help |
| <kbd>q</kbd> <kbd>Ctrl</kbd>+<kbd>C</kbd> | Quit |

The status bar shows platform, language, pages version and update date.
Colors assume a dark terminal; use `ssh -t -p 2222 host -- --theme light`
for a light one, or `ssh -t -p 2222 host -- --no-color`. `-p` and `-L` set the starting platform
and language. It is read-only and the search is limited to 64 characters.
Sessions end after 10 minutes without a key press and after one hour in
any case; at most 64 run at once.

#### Connection limits

Each client address may hold at most `TLDR_SSH_MAX_PER_IP` SSH connections
at once (default 32), and open new ones at about 2 per second (bursts of
20). The server accepts at most 256 connections in total. If many people
reach the server through one address (an office NAT, a VPN gateway or a
reverse proxy), raise the per-address limit:

```sh
docker run -d -p 8080:8080 -p 2222:2222 -v tldr-data:/data \
  -e TLDR_SSH_MAX_PER_IP=100 ghcr.io/spikethedragon40k/tldr-docker
```

or in `compose.yaml`:

```yaml
    environment:
      TLDR_SSH_MAX_PER_IP: 100
```

Lower it (for example to `4`) on a server open to the internet. A client
over the limit is disconnected immediately.

Options: `-p`/`--platform`, `-L`/`--language`, `-s`/`--search`,
`-r`/`--random`, `-v`/`--version`, `--no-color`, `--theme light|dark`,
`-h`/`--help`. Any user name works.

The SSH server is built in (no OpenSSH, no shell). It only shows pages:
command names must match `^[a-z0-9][a-z0-9._+-]{0,63}$`, and shells,
SFTP and other subsystems, port and agent forwarding, X11 and environment
variables are all refused. Each connection serves one lookup or one
interactive session.

The host key (Ed25519) is generated on first start and kept in
`/data/ssh_host_ed25519_key`, so the fingerprint stays the same across
restarts and image updates; its fingerprint is logged at startup. Without a
writable `/data` the key changes on every restart.

To restrict access, set `TLDR_SSH_AUTH=keys` and put an OpenSSH
`authorized_keys` file at `/data/authorized_keys`. Changes to it apply
without a restart; key options (`from=`, `command=`, …) are not supported
and make the file invalid, and an invalid or removed file denies everyone.

Shell alias:

```sh
tldr() { ssh -p 2222 tldr.example.internal "$@"; }
```

### JSON API

| Route | Description |
|---|---|
| `GET /api/status` | Pages version, update date, counts, languages, platforms, updater state |
| `GET /api/pages/{platform}/{cmd}?lang=` | One page: description, examples with placeholder tokens, source link, raw Markdown |
| `GET /api/search?q=&lang=` | Search results with summaries |
| `GET /api/index?lang=` | All commands with platforms and summaries (gzip supported) |
| `GET /healthz` | `ok` |

The API is read-only, sets no cookies and allows cross-origin requests.
`GET /api` describes it. `/api/index` supports `ETag` revalidation.

## Configuration

| Variable | Default | Purpose |
|---|---|---|
| `TLDR_HTTP_PORT` | `8080` | HTTP port (never needs root) |
| `TLDR_SSH_PORT` | `2222` | SSH port; `0` disables SSH |
| `TLDR_SSH_MAX_PER_IP` | `32` | Concurrent SSH connections (lookups and interactive sessions) allowed from one client address, 1–256 |
| `TLDR_SSH_AUTH` | `none` | `none`: anyone may connect; `keys`: only keys in `/data/authorized_keys` |
| `TLDR_UPDATE_INTERVAL` | `24h` | How often to check for new pages (`12h`, `7d`, …, at least `1h`); `0` disables runtime updates |
| `TLDR_SOURCE_URL` | GitHub releases | Where to get pages: a base URL holding `tldr.zip` and `tldr.sha256sums` (an internal mirror), or a directory inside the container |
| `TLDR_BASE_PATH` | `/` | Serve under a sub-path behind a reverse proxy |
| `TLDR_LANG` | `en` | Default language |
| `TLDR_PLATFORM` | `auto` | Preferred platform; `auto` tries `common`, `linux`, `osx`, `windows`, then the rest. A platform's page wins over a translation of another platform's page, as in the official clients |
| `TLDR_LOG_QUERIES` | `false` | Log queried command names (never client addresses) |
| `TLDR_TRUSTED_PROXIES` | (none) | Comma-separated IPs/CIDRs whose `X-Forwarded-For` is trusted (used for rate limiting) |
| `TLDR_DATA_DIR` | `/data` | Updated pages, SSH host key and `authorized_keys`. A `pages.tar.gz` here overrides the baked-in pages |
| `TLDR_PAGES_FILE` | `/usr/share/tldr-server/pages.tar.gz` | Baked-in pages (archive or directory) |

See [`compose.yaml`](compose.yaml) for a hardened Compose setup, and
[`docs/compose/`](docs/compose) for complete examples:

| File | Setup |
|---|---|
| [`reverse-proxy.yaml`](docs/compose/reverse-proxy.yaml) | Behind Caddy with HTTPS, under `/tldr`, trusted proxy for rate limits |
| [`air-gapped.yaml`](docs/compose/air-gapped.yaml) | No internet: internal mirror, or baked-in pages only |
| [`ssh-keys-only.yaml`](docs/compose/ssh-keys-only.yaml) | SSH only for listed public keys |
| [`http-only.yaml`](docs/compose/http-only.yaml) | curl, browser and API, no SSH |

### Reverse proxy

tldr-server does not terminate TLS. Put it behind your proxy and, for
correct per-client rate limits, set `TLDR_TRUSTED_PROXIES` to the proxy's
address. To serve it under a sub-path, set `TLDR_BASE_PATH=/tldr`.

## Updating pages

Each image contains the tldr-pages release it was built with, so it works
offline from the first start. Images are rebuilt automatically when
tldr-pages publishes a new release, and weekly for security fixes.

The running server also updates its pages: every `TLDR_UPDATE_INTERVAL` it
downloads the release's checksum file and, only if the archive changed,
the archive itself. A new release is verified against its SHA-256 checksum,
unpacked with path and size limits, fully parsed, and refused if it would
remove more than half of the pages. Only then is it swapped in, atomically
and without a restart, and saved to `/data/pages.tar.gz`, which takes
precedence over the baked-in pages on the next start. If anything fails,
the current pages stay in place and the server retries within the hour.
`/api/status` shows the version and the updater's last check, last update,
next check and last error.

Memory use is about 75 MB, briefly more while an update is swapped in (old
and new pages coexist) and with many SSH sessions; the image sets
`GOMEMLIMIT=128MiB`, so keep any memory limit at 192 MB or more, as in
`compose.yaml`.

To update now, run `docker exec <container> /tldr-server update`; the
running server picks up the new pages within a minute.

For an air-gapped network, mirror the two release assets internally and set
`TLDR_SOURCE_URL` to their base URL (a path ending in the release tag, such
as `https://mirror.internal/tldr/v2.3`, also sets the version shown), or set
`TLDR_UPDATE_INTERVAL=0` to rely on image updates only.

## Security

- Distroless static base, single static binary, runs as UID 65532, no shell.
- Works with `--read-only` and `--cap-drop ALL`.
- Page content is treated as untrusted: control and escape characters are
  stripped before terminal output, and HTML output is escaped. The page
  archive is checked for unsafe paths and size limits.
- Pages are verified against the release's SHA-256 checksums at build time
  and at every runtime update; an update never replaces working pages with
  broken ones.
- SSH: lookups only. No shell, no SFTP, no forwarding of any kind, no
  environment variables, one lookup per connection, optional public-key
  access control. The server does not reveal its version in the SSH banner.
- Strict security headers (CSP with same-origin scripts only and no inline
  code, no framing, `nosniff`, `no-referrer`), no cookies, no external
  requests from the browser. Page content is inserted with `textContent`,
  never as HTML.
- Request size limits, timeouts and per-client rate limiting on HTTP
  search; on SSH, per-client connection rate limits, concurrent connection
  limits (overall and per client) and handshake and session timeouts.
- Few dependencies: the Go project's own
  [`golang.org/x/crypto`](https://pkg.go.dev/golang.org/x/crypto/ssh) for
  SSH, and Charm's `bubbletea`, `bubbles` and `lipgloss` for the terminal
  browser.
- Every parser of untrusted input is fuzz-tested, and the image is
  load- and abuse-tested (floods, slow clients, oversized input).
- To report a vulnerability, see [SECURITY.md](SECURITY.md).
- Images ship SBOM and provenance attestations and are signed with cosign:

  ```sh
  cosign verify ghcr.io/spikethedragon40k/tldr-docker:latest \
    --certificate-identity-regexp '^https://github.com/SpikeTheDragon40k/tldr-docker/\.github/workflows/publish\.yml@refs/(tags/v|heads/main)' \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com
  ```

## Image tags

The same signed images are published to two registries:

- GitHub Container Registry: `ghcr.io/spikethedragon40k/tldr-docker` (recommended, no pull limits)
- Docker Hub: [`buck40k/tldr-docker`](https://hub.docker.com/r/buck40k/tldr-docker)

| Tag | Meaning |
|---|---|
| `latest` | Latest tldr-server release with the latest pages |
| `X.Y.Z`, `X.Y` | tldr-server release (git tag `vX.Y.Z`) |
| `X.Y.Z-beta.N` | Pre-release for testing; never moves `latest` or the other tags |
| `YYYY.MM.DD` | Build date |
| `pages-vX.Y` | Built with this tldr-pages release |

Platforms: `linux/amd64`, `linux/arm64`, `linux/arm/v7`.

## Development

```sh
go test -race ./...
node --test web/jstest/*.test.mjs                  # JavaScript unit tests, no npm needed
TLDR_PAGES_FILE=testdata/pages TLDR_DATA_DIR=/tmp/tldr go run ./cmd/tldr-server serve
ssh -p 2222 localhost tar
go run ./cmd/fetch-pages -out pages.tar.gz          # real pages, verified
TLDR_PAGES_FILE=pages.tar.gz go run ./cmd/tldr-server serve
docker build -t tldr-server:dev .
```

Build arguments: `TLDR_PAGES_RELEASE` (tldr-pages tag, default `latest`),
`TLDR_PAGES_SOURCE` (mirror base URL holding `tldr.zip` and
`tldr.sha256sums`, for air-gapped builds), `GOPROXY` (Go module proxy, for
air-gapped builds) and `VERSION`.

Fuzz tests cover everything that handles untrusted input: the page parser
and renderers, the archive loader and repacker, search, HTTP handlers, the
SSH command parser and the terminal interface. Run one with, for example,
`go test ./internal/sshserver -run '^$' -fuzz FuzzParseCommand -fuzztime 1m`.

Renderer output is covered by golden files; refresh them with
`go test ./internal/render -update` and review the diff.

## License

The tldr-server code is licensed under the [MIT License](LICENSE). The
tldr pages bundled in the image are licensed under
[CC BY-SA 4.0](LICENSE-PAGES) by the tldr-pages contributors. Both licenses
are included in the image under `/usr/share/licenses/tldr-server/`.
