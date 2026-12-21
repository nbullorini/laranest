# Architecture

Laranest is a single Go binary that runs as a **systemd user service** (on
Windows, a background process started at sign-in; on macOS, a launchd agent). It serves a web panel, runs
each registered Laravel app with its own PHP-FPM pool (php-cgi workers on
Windows) and workers, and routes `https://<app>.localhost` to them through an
embedded Caddy. Everything runs as the current user: no root or administrator
rights, no containers. The Windows and macOS specifics are [below](#windows).

```
Browser (Windows or Linux) ──► embedded Caddy (127.0.0.1:80 / :443)
                                 ├─ laranest.localhost   → panel UI + API (also 127.0.0.1:9150)
                                 ├─ <app>.localhost      → php-fpm pool of the app (unix socket)
                                 └─ reverb-<app>.localhost → Reverb
                               systemd --user (laranest.slice)
                                 └─ laranest-<app>-{web,queue,horizon,scheduler,reverb,vite}.service
CLI `laranest` ─► same API, or runs PHP/Composer/Node directly
```

## Components

| Piece | Choice | Why |
|---|---|---|
| Daemon + CLI | Go, one static binary (`cmd/laranest`) | Trivial install, no dependency on the PHP it manages |
| Proxy / TLS | Caddy embedded as a library (`internal/proxy`) | Reverse proxy, FastCGI, local CA (`tls internal`) |
| Processes | Transient systemd user units (`internal/units`, go-systemd) | Restart with backoff, cgroup kills (no orphans), journald logs, apps survive daemon restarts |
| PHP | Static glibc builds made with static-php-cli (`php/`, `.github/workflows/php.yml`) | Same PHP on every machine, downloaded per user without sudo |
| UI | Vue 3 + TypeScript + Naive UI (`web/`), embedded with `go:embed` | Familiar to Laravel developers; built into the binary |
| State | JSON in `~/.config/laranest`, runtimes in `~/.local/share/laranest`, logs/CA in `~/.local/state/laranest` (Windows: `%LOCALAPPDATA%\Laranest\{config,data,state}`; `LARANEST_HOME` moves all three) | No external services |

## Running an app

- **web:** an unprivileged PHP-FPM pool per app (`php-fpm -c <php.ini> -y <conf> -F`),
  listening on `$XDG_RUNTIME_DIR/laranest/<app>.sock` (unix socket paths are
  limited to 108 bytes, so they don't live in the state dir).
- **queue / horizon, scheduler, reverb, vite:** optional per app, each its own
  unit. Laravel < 8 gets a `schedule:run` loop instead of `schedule:work`.
- Units get a `PATH` with Laranest's `php`/`composer` shims first, so tools
  that shell out to `php artisan` (laravel-vite-plugin, Wayfinder, Ziggy) use
  the project's PHP, not whatever the system has.
- Caddy serves existing files from `public/` and sends everything else to
  `index.php` over FastCGI. HTTPS apps redirect plain HTTP with a 308.

## PHP selection

1. The version pinned in the app settings, or else
2. the newest version allowed by **all** of: `require.php` in `composer.json`,
   the `php` requirement of every package in `composer.lock` (what Composer
   enforces), and the newest PHP the installed Laravel supports
   (5 → 7.4, 6/7 → 8.0, 8 → 8.1, 9 → 8.2, 10 → 8.3, 11 → 8.4).
3. If it isn't installed, it is downloaded from the `php` release (manifest +
   sha256), falling back to static-php-cli's generic set for versions or
   architectures Laranest doesn't build. System (apt) PHP is ignored unless
   `use_system_php` is set: every machine behaves the same.

Composer constraint syntax is normalized before matching (`|`, `,`, spaces,
and Composer's `~8.0` meaning `>=8.0 <9.0`).

## Detection and warnings

When an app is added (and on "Re-detect"): Laravel version, PHP requirement,
packages (Horizon, Reverb, Octane, Pulse, Livewire, Inertia), queue driver,
scheduled tasks (`schedule:list`) and Vite. That gives the recommended
processes. On Laravel 11+, a `.env` that leaves out `QUEUE_CONNECTION` or
`DB_CONNECTION` gets the framework's defaults (the `database` queue, SQLite).

On every view, fast checks run: `.env`/`APP_KEY`/`APP_URL`, permissions,
missing extensions (`ext-*` of `composer.json` and `composer.lock`), Vite CORS
and stale `public/hot`, Reverb variables. Slower checks are cached for 60 s and
open real connections with the `.env` credentials: MySQL/MariaDB/PostgreSQL/
SQLite (auth, missing database, unmigrated, missing driver tables), Redis
(auth, DB index, phpredis/predis client), Memcached, SMTP greeting,
Meilisearch/Typesense, S3 endpoints, `storage:link`, Docker/Sail hostnames, and
a request to the app's home page that surfaces the last logged exception on a
5xx.

Laranest never edits `.env` silently: fixes show a diff and need confirmation.

## HTTPS

Caddy's internal CA ("Laranest Local CA") issues certificates for
`*.localhost` on the fly. Trusting it (`laranest trust` or the panel button):

- **WSL, browsing from Windows:** `certutil.exe -user -addstore Root` — no admin
  rights; Windows asks for confirmation.
- **Ubuntu with local browsers:** the system store (sudo) plus the NSS
  databases of Chrome/Chromium and Firefox (deb and snap), via
  smallstep/truststore.

The apps' own PHP and Node trust it without touching the system: PHP gets
`-d openssl.cafile=<bundle>` and Node `NODE_EXTRA_CA_CERTS`.

## WSL specifics

- `*.localhost` resolves to loopback in browsers, so no hosts files are edited;
  WSL's localhost forwarding carries the traffic from Windows.
- WSL doesn't open logind sessions: the installer enables lingering first, or
  `systemctl --user` doesn't exist on a fresh distro.
- WSL stops a distro shortly after its last terminal closes, even with systemd
  services running. The panel offers (with confirmation) to set
  `instanceIdleTimeout=-1` in `%UserProfile%\.wslconfig`, and optionally a
  startup script that boots the distro at Windows sign-in.
- The npm that Windows adds to `PATH` (`/mnt/c/...`) is ignored.

## Windows

The same binary, built for Windows, replaces the Linux pieces it can't use:

| Linux | Windows |
|---|---|
| systemd user service + lingering | `laranest install` copies itself to `%LOCALAPPDATA%\Programs\Laranest`, adds that to the user PATH and registers `laranestw.exe` under `HKCU\…\Run`. `laranestw.exe` is a tiny GUI-subsystem launcher (embedded in `laranest.exe`) that starts `laranest serve` with no console window. |
| Transient systemd units | An in-process supervisor (`internal/units/supervisor.go`, shared with macOS): every process runs suspended → in its own **Job Object** (`KILL_ON_JOB_CLOSE`) → resumed, so stopping it kills its whole tree and nothing outlives the daemon, even if it crashes. Restart with the same 1s → 30s backoff; output to a log file and to the live logs. The apps stop with the daemon, and `Boot` starts them again. |
| PHP-FPM on a unix socket | `laranest cgi-pool`: 4 `php-cgi -b 127.0.0.1:<port>` workers per app (php-cgi serves one request at a time), restarted when they exit; Caddy load-balances them (`least_conn`, retrying while one restarts). |
| Static PHP builds (static-php-cli) | The official non-thread-safe x64 builds from windows.php.net (`releases.json`, sha256-checked), with every common extension enabled from `ext\` plus phpredis from PECL, and the Visual C++ runtime DLLs next to `php.exe` (`vcruntime-x64.zip` in the `php` release: a fresh Windows without the Redistributable works too). PHP's OpenSSL doesn't read the Windows store: the CA bundle is Mozilla's list (from curl.se) plus Laranest's CA. |
| `php` / `composer` symlinks | `php.exe` / `composer.exe` hard links to `laranest.exe` (symlinks need privileges). `execve` doesn't exist: the CLI runs the child on the same console and exits with its code. |
| `npm` from the Node bin dir | `node npm-cli.js`: npm/npx are `.cmd` scripts, which can't be started without a shell. |
| `laranest trust` via WSL interop | `certutil.exe -user -addstore Root` directly. |

Not available on Windows: Horizon (`pcntl`): `queue:work` runs instead, and
`ext-pcntl`/`ext-posix` requirements get a hint to install with
`--ignore-platform-req`. Vite is killed without a signal, so Laranest removes
the `public/hot` it leaves behind. Windows' socket errors are localized, so
port problems are explained from the error code (`WSAEADDRINUSE`,
`WSAEACCES` for ranges reserved by Hyper-V).

## macOS

macOS has no systemd either; it reuses the Windows supervisor and keeps the
rest of the Linux pieces:

| Linux | macOS |
|---|---|
| systemd user service + lingering | A launchd agent of the user, `~/Library/LaunchAgents/dev.laranest.plist` (`RunAtLoad`, restarted by launchd unless it exits cleanly), loaded with `launchctl bootstrap gui/<uid>` (`user/<uid>` without a desktop session). |
| Transient systemd units | The in-process supervisor. Each process leads a **process group** of its own: stopping it signals the whole group (SIGTERM, SIGKILL after 8s). Groups outlive their parent, so the running ones are recorded in `state/process-groups.json` with the boot time, and a daemon that starts after a crash kills the ones left behind. |
| PHP-FPM, logs to journald | The same PHP-FPM pool on a unix socket, logging to stderr, which the supervisor reads. |
| Static PHP builds | static-php-cli's macOS builds (`common` extension set), until the `php` release has macOS builds of its own (`manifest-macos.json`). |
| `laranest trust`: system store + NSS | The System Keychain (Safari, Chrome; macOS asks for your password), plus Firefox's profiles when `certutil` is installed (`brew install nss`). |
| `laranest setup-ports` | Not available yet: macOS lets users bind 80/443 only on every interface, which would expose the apps to the network, so the proxy stays on 127.0.0.1:8080/8443. |

## Dumps

With *Capture dump() and dd()* on, the app's processes get
`VAR_DUMPER_FORMAT=tcp://127.0.0.1:<port>` (as an environment variable, and
as a FastCGI parameter for the web), which Laravel and Symfony's VarDumper
honour: dumps go to that port instead of the output. A `dumps` process listens
there: `dump-server.php` (embedded, written to the data dir), run with the
app's PHP and its own `vendor/`, so Symfony's `DumpServer` and dumpers of the
project's version decode and render each dump (HTML and text). It posts them to
the daemon, which keeps the last 200 per app in memory for the panel (each
shown in a sandboxed frame) and the MCP server (`get_dumps`, as text).

## laranest.json

A project's committed settings (`detect.ProjectConfig`): PHP, HTTPS,
processes (only the ones listed; the rest keep Laranest's recommendation),
command overrides, custom processes and the web mode. Unknown fields are
errors, so a typo is reported instead of ignored. The app stores the SHA-256
of the file it last applied: on add, start and re-detect a different file is
applied again (a running app restarts with it; validated first; a broken one is a warning and leaves the
settings alone). Saving from the panel writes the app's current settings and
records their hash. On Windows, saving keeps a `horizon: true` from the file,
as Windows runs `queue:work` instead.

## Xdebug

Turned on per app, it is loaded only into that app's web process, as `-d
zend_extension=…` plus `xdebug.mode=debug`, `start_with_request=trigger`,
`client_host=localhost` and `client_port=9003`, so a request only debugs when the
browser sends the trigger. Where it comes from:

- **Laranest's Linux builds:** the PHP workflow builds `xdebug.so` (Xdebug's
  latest stable from PECL) with each PHP and publishes it as
  `xdebug-<version>-linux-<arch>.so`, listed as `xdebug_url`/`xdebug_sha256`
  next to that PHP in the manifest (older Laranest versions ignore those).
  It is downloaded into the version's folder the first time an app turns
  Xdebug on.
- **Windows:** `php_xdebug.dll` from PECL, like phpredis.
- **System PHP:** the distribution's package, if installed.
- **static-php's generic builds** (macOS for now) can't load extensions.

Turning it on downloads it and checks that PHP loads it before the app
restarts.

## Sharing

*Share* runs `cloudflared tunnel --url http://127.0.0.1:<HTTP port>` as the
app's `share` process: a Cloudflare quick tunnel (no account; the system's
`cloudflared` if it is on PATH, otherwise the latest release, checked against
GitHub's SHA-256 digest of the asset). Laranest reads the random
`https://<words>.trycloudflare.com` address from its output and routes that
host on the HTTP port to the app with `HTTPS=on` (and `X-Forwarded-Proto` for a
web command), so Laravel builds its URLs with the public address. The tunnel
stops with the app, on *Stop sharing*, and when the daemon restarts.

## Ports

Few ports are involved, and none is chosen per app for the web:

- **Panel** 9150 (the first free of 9150–9153 on the first run).
- **Proxy**: one HTTP and one HTTPS port for every app (80/443, else the
  first free of 8080…/8443/9443), routing by host name.
- **PHP**: a unix socket per app on Linux; on Windows 4 consecutive ports in
  19100–19999, probed when the app starts (skipping other apps', Reverb's and
  Hyper-V's reserved ranges) and released when it stops.
- **Dumps**: a port per app in 18080–18999 while capture is on.
- **Reverb**: one port per app in 18080–18999, kept in `apps.json`; if
  another program took it, the app moves to a free one when it starts.
  Browsers reach it through the proxy (`reverb-<app>.localhost`), so `.env`
  keeps the proxy's port.
- **Vite** picks its own (5173 or the next free one) and writes it to
  `public/hot`. When `vite.config` pins a port with `strictPort` and another
  program holds it, the panel says so.

## Updates

`laranest update` and the panel's *Update* compare the SHA-256 of the
running binary with the latest release's `SHA256SUMS` (so a re-published
release, or a local build, is told apart too), download and verify the new
binary, and then:

- **Linux:** rename it over the installed one (atomic; running processes keep
  the old file) and `systemctl --user restart laranest`; the apps' units keep
  running.
- **macOS:** the same rename, then `launchctl kickstart -k`; the apps restart
  with the daemon.
- **Windows:** run its `install` detached, which stops the daemon (and the
  apps), replaces `%LOCALAPPDATA%\Programs\Laranest\laranest.exe` and starts
  the new one, which starts the apps again.

## MCP server

`laranest mcp` (`internal/mcpserver`, on the official Go SDK) speaks the Model
Context Protocol on stdio for AI clients. It is a thin client of the daemon's
HTTP API, so assistants get the panel's features with its validations: tools
to list, inspect, add, update (advanced settings included), start, stop,
restart and remove apps, read the processes' output and the Laravel log
(`storage/logs`, parsed by level), set `.env` values, apply a warning's fix,
run php/composer/npm/npx/node commands and manage PHP versions. Tools carry
read-only/destructive hints so clients can ask before the risky ones.

## Security

The panel can run commands, so it listens on `127.0.0.1` only, rejects foreign
`Host` headers (DNS rebinding) and cross-origin mutating requests (CSRF).

Loopback is shared by every user of the machine, so the API (everything under
`/api/` except `/api/health`) also needs the owner's token: a random value in
`<config dir>/token`, readable only by that user (`0600`; on Windows,
`%LOCALAPPDATA%`'s per-user ACL). The CLI, the MCP server and the dump server
(through its environment, not its arguments, which `ps` shows) send it as
`Authorization: Bearer`. Links never carry the token, as a browser's
arguments are visible to every user (`ps`, `/proc`): `laranest open` asks the
daemon (`POST /api/signin-code`, with the token) for a one-time code, valid
for 60 seconds and kept only in the daemon's memory, and opens `/?code=…`.
The UI removes it from the address bar and trades it for the token
(`POST /api/signin`, the only API route besides `/api/health` that needs no
token; the code is compared in constant time and works once). The installer
prints such a link too, or, if the daemon isn't answering yet, one with the
token (`/?token=…`, in the user's own terminal), which the UI still accepts.
The UI keeps the token in `localStorage`, which is per port, unlike cookies,
which every server on `localhost` would receive. The UI's own files are
public: without a token it asks for one. The API takes the token as a query
parameter (`?token=`) only on log streams (`GET /api/apps/{id}/logs/{process}`),
as `EventSource` can't send headers; everything else needs the header.

## Releases

- Every push to main and pull request that touches code runs CI (Linux
  x64/ARM64: unit tests + an end-to-end smoke test; macOS Intel: unit
  tests + an end-to-end test of the launchd install, `test/e2e/macos.sh`, which
  runs on Apple silicon on demand, `macos-arm64.yml`, as those runners are
  often unavailable;
  Windows: unit tests + build) and the full Windows regression (`windows-e2e.yml`, ~15 min).
- `make publish RELEASE=vX.Y.Z` tags the current commit; the Release
  workflow waits for (or reads) that commit's CI and Windows regression on
  main — it doesn't test again, and a failed or missing run stops the
  release — then builds and publishes
  `laranest-{linux,darwin}-{amd64,arm64}`, `laranest-windows-amd64.exe`, `install.sh`,
  `install.ps1` and `SHA256SUMS`. Binaries embed the version and the commit
  (e.g. `v0.1.1+60680ba`).
- The PHP workflow rebuilds only the minors with a new patch on php.net (or
  everything when `php/extensions.txt` changes) and merges them into the
  rolling `php` release.

## Dependencies

Existing libraries and tools over custom code: Caddy, go-systemd, cobra,
Masterminds/semver, godotenv, smallstep/truststore, go-sql-driver/mysql, pgx,
go-redis, modernc.org/sqlite, static-php-cli, Naive UI, ansi_up, fuse.js.
PrimeVue was dropped because v5 requires a commercial license key.
