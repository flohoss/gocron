# Configuration

GoCron reads `./config/config.yaml` by default. Override the path with `--config /path/to/config.yaml`. On first boot the file is created automatically from [`config/config.example.yaml`](../config/config.example.yaml) — the commented reference config — ready for you to adjust.

## Contents

- [Job defaults](#job-defaults)
- [Jobs](#jobs)
- [Execution](#execution)
- [Software](#software)
- [Environment overrides](#environment-overrides-gc)
- [Running behind a proxy](#running-behind-a-proxy)
- [Streaming behind a proxy](#streaming-behind-a-proxy)
- [Request logging](#request-logging)
- [Rate limiting](#rate-limiting)
- [CORS](#cors)
- [Configuration reloads](#configuration-reloads)
- [Database location](#database-location)
- [Single sign-on (OIDC)](#single-sign-on-oidc)

```yaml
time_zone: 'UTC' # All schedules run in this time zone (applied on config reload)
log_level: 'info' # debug | info | warn | error
delete_runs_after_days: 7 # Delete run history after N days (0 = keep forever)
db:
  location: '.' # Absolute, or relative to the config file
  name: 'db.sqlite'

server:
  address: '0.0.0.0'
  port: 8156
  # Set when behind a reverse proxy so the real client IP is used
  # trusted_proxies: ['10.0.0.0/8']
  # cors:
  #   allow_origins: ['https://gocron.example.com'] # Defaults to '*'
  # rate_limit: # Disabled by default
  #   enabled: true
  #   rate: 20 # Requests per second per client IP
  #   burst: 40

execution:
  parallel: [] # Named buckets of jobs allowed to run concurrently

job_defaults:
  cron: '0 3 * * 0' # Inherited by jobs without their own cron
  # timeout: '30s'                # Optional: inherited by jobs without their own timeout
  # retries: 2                    # Optional: inherited by jobs without their own retries
  envs:
    - key: SLEEP_TIME
      value: '5'
  pre_commands:
    - echo "Starting backup..."
  post_commands:
    - echo "Backup finished!"

jobs:
  - name: 'Nightly Backup'
    cron: '0 5 * * 0' # Overrides job_defaults.cron
    timeout: '30s' # Abort a single command after this duration
    retries: 2 # Retry each failing command up to N times
    disable_fail_fast: false # Stop on first failing command (default)
    envs:
      - key: RESTIC_REPOSITORY
        value: '/backups/nightly'
    commands:
      - restic backup /data
      - restic forget --keep-daily 7
```

## Job defaults

The `job_defaults` block defines values inherited by every job that doesn't override them:

| Field           | Required | Description                                                      |
| --------------- | -------- | ---------------------------------------------------------------- |
| `cron`          | no       | Default cron expression for jobs without one.                    |
| `timeout`       | no       | Abort any single command after this duration (e.g. `30s`, `5m`). |
| `retries`       | no       | Retry each failing command up to N additional times.             |
| `envs`          | no       | Environment variables applied to every job.                      |
| `pre_commands`  | no       | Commands run once before the job's own commands.                 |
| `post_commands` | no       | Commands run once after the job's commands.                      |

## Jobs

Each job in the `jobs` list runs its `commands` in sequence:

| Field               | Required | Description                                                                                                                     |
| ------------------- | -------- | ------------------------------------------------------------------------------------------------------------------------------- |
| `name`              | yes      | Human-readable job name (shown in the UI).                                                                                      |
| `cron`              | no       | Cron expression. Overrides `job_defaults.cron`. If neither is set, the job is manual-only (equivalent to `disable_cron: true`). |
| `disable_cron`      | no       | If `true`, the job only runs when triggered manually.                                                                           |
| `timeout`           | no       | Per-command timeout. Overrides `job_defaults.timeout`.                                                                          |
| `retries`           | no       | Per-command retry count. Overrides `job_defaults.retries`.                                                                      |
| `disable_fail_fast` | no       | If `true`, continue remaining commands after a failure. Default `false`.                                                        |
| `envs`              | no       | Per-job environment variables. Merged with `job_defaults.envs` — job-specific values override defaults with the same key.       |
| `commands`          | yes      | Shell commands executed in order.                                                                                               |

Each command runs through `sh -c`, so you can use pipes, redirects, and shell features directly — no need to wrap commands in `sh -c '...'` yourself:

```yaml
commands:
  - echo "hello" | wc -l
  - echo "to stderr" >&2
  - if [ -f /data/backup.lock ]; then echo "locked"; exit 1; fi
```

For multi-line scripts, use YAML block scalars:

```yaml
commands:
  - |
    if [ -f /data/backup.lock ]; then
      echo "locked"
      exit 1
    fi
    echo "proceeding"
```

## Execution

GoCron runs jobs sequentially by default. `execution.parallel` defines named parallel buckets, each grouping jobs that may run concurrently.

```yaml
execution:
  parallel:
    - name: 'Nightly Backups'
      jobs:
        - 'Nightly Backup'
        - 'Nightly Cleanup'
    - name: 'Reports'
      jobs:
        - 'Report Export'
        - 'Nightly Cleanup'

jobs:
  - name: 'Nightly Backup'
    commands:
      - backup.sh
  - name: 'Nightly Cleanup'
    commands:
      - cleanup.sh
  - name: 'Report Export'
    commands:
      - report.sh
  - name: 'Health Ping'
    commands:
      - ping.sh
```

| Job             | Nightly Backups | Reports | Sequential | How it runs in one run                                   |
| --------------- | --------------- | ------- | ---------- | -------------------------------------------------------- |
| Nightly Backup  | ✓               | —       | —          | In `Nightly Backups`, alongside `Nightly Cleanup`.       |
| Nightly Cleanup | ✓               | ✓       | —          | Once, in its first configured bucket, `Nightly Backups`. |
| Report Export   | —               | ✓       | —          | In `Reports`, after `Nightly Backups` finishes.          |
| Health Ping     | —               | —       | ✓          | Sequential, after all bucket groups.                     |

Run order when all four jobs are selected:

1. `Nightly Backups`: `Nightly Backup` and `Nightly Cleanup` run concurrently.
2. `Reports`: `Report Export` runs after `Nightly Backups` finishes; `Nightly Cleanup` does not run again.
3. Sequential: `Health Ping` runs after `Reports` finishes.

Bucket groups run in the order listed under `execution.parallel`. Jobs in the same bucket run concurrently with each other. Buckets run sequentially, one after another, and never overlap each other or sequential jobs. A run triggered while another run is active is skipped, not queued, same as sequential jobs. A job may be listed in more than one bucket; its bucket memberships are shown in the UI, and it executes once per run in its first configured bucket. Jobs not listed run sequentially. Bucket names must be non-empty and unique, and each bucket must list at least one job. Job entries are matched by job name (case-insensitive) or slug; unknown, blank, or empty entries are rejected when the config loads, and duplicate matches within a bucket are deduplicated.

Each job keeps its own environment variables and run logs, so parallel jobs cannot overwrite each other's environment. Use per-job `timeout` to bound commands.

## Software

Install common backup and container tools at startup instead of rebuilding the image: `apprise`, `borgbackup`, `docker`, `git`, `podman`, `rclone`, `rdiff-backup`, `restic`, `rsync`, `logrotate`, `sqlite3`, and `kopia`.

```yaml
software:
  - name: 'restic'
    version: '0.14.0'
  - name: 'git'
  - name: 'rsync'
```

Debian-only — on any other system, including non-Debian Linux hosts, installation is skipped safely. Versions use the tool's own package format: `1.2.0` for **apprise** (pipx), standard apt versions everywhere else (e.g. `5:24.0.5-1~debian.11~bullseye` for **docker**). Recreate the container for changes to take effect.

## Environment overrides (`GC_`)

The YAML config file is the source of truth for instance setup — put your general configuration there. Environment variables with the `GC_` prefix are for the values you don't want to write into the file: secrets (like `auth.oidc.client_secret`), and container-specific overrides in orchestration setups. Dots become underscores and keys are uppercased.

- `GC_LOG_LEVEL=debug` overrides `log_level`
- `GC_SERVER_PORT=9000` overrides `server.port`
- `GC_AUTH_OIDC_CLIENT_SECRET=...` overrides `auth.oidc.client_secret`

List values take comma-separated entries, e.g. `GC_SERVER_TRUSTED_PROXIES=10.0.0.0/8,192.168.0.0/16`.

Every scalar setting supports its `GC_` override whether or not the key exists in the config file. Overrides are validated like the file: an invalid value (such as a malformed CIDR) aborts the start instead of being silently dropped.

Not supported via environment: `jobs`, `job_defaults`, `execution.parallel`, `terminal.allowed_commands`, `healthcheck.start/end/failure`, and `software` — these are complex values and belong in the config file.

## Running behind a proxy

By default GoCron uses the IP and scheme of the direct connection, so a forwarded header cannot be spoofed. When a reverse proxy sits in front, set `server.trusted_proxies` to the proxy addresses that may set `X-Forwarded-For` and `X-Forwarded-Proto`:

```yaml
server:
  trusted_proxies:
    - '10.0.0.0/8'
    - '192.168.1.5/32'
```

Only these peers are trusted; requests arriving directly are still attributed to their own IP and scheme. This affects `remote_ip` in request logs, rate limiting, and the OIDC callback URL derived from `X-Forwarded-Proto` when `server.app_url` is unset.

When single sign-on is enabled, the same host must forward `/api/auth/`, and the callback URL you register must be the browser-facing address, not the container's internal one. Set `server.app_url` when the browser-facing origin differs from what the server sees, or trust the proxy via `server.trusted_proxies` so `X-Forwarded-Proto` is honoured.

## Streaming behind a proxy

The live log view uses Server-Sent Events on `/api/events`. Traefik, Caddy, and Go-based proxies need no extra configuration: Go's reverse proxy recognizes `text/event-stream` and flushes every write to the client immediately, ignoring any configured flush interval.

Two proxy features buffer responses and will delay or break streaming if you attach them:

- **Traefik `buffering` middleware** — buffers response bodies to enforce size limits. Do not attach it to the `/api/events` route.
- **Traefik `compress` middleware** — compresses responses, which buffers them. Exclude the stream explicitly:

  ```yaml
  http:
    middlewares:
      compress:
        compress:
          excludedContentTypes:
            - text/event-stream
  ```

nginx buffers proxied responses by default, so the stream needs one of:

```nginx
location /api/events {
    proxy_buffering off;
}
```

GoCron sends `X-Accel-Buffering: no` on the stream, which tells nginx to disable buffering for that response without any nginx configuration. Other proxies ignore the header.

## Request logging

Request logs are emitted only at `log_level: debug`, so a normal run stays quiet. Set `log_level: 'debug'` to log every request with method, URI, status, latency, and `remote_ip`.

## Rate limiting

Per-IP rate limiting is off by default. Enable `server.rate_limit` to protect the API from request floods:

```yaml
server:
  rate_limit:
    enabled: true
    rate: 20 # Requests per second allowed per client IP
    burst: 40 # Requests allowed at once before the limit applies
```

Limits are applied per client IP (respecting `trusted_proxies`). Rejected requests get `429 Too Many Requests` with `Retry-After` and `X-RateLimit-*` headers.

## CORS

Cross-origin access defaults to `*`, which suits running the UI and API on the same host. To restrict it:

```yaml
server:
  cors:
    allow_origins: ['https://gocron.example.com']
```

The `Access-Control-Allow-Methods` value in preflight responses is Echo's default list (`GET, HEAD, PUT, PATCH, POST, DELETE`). It is advisory: a browser can only reach routes the API actually registers.

## Configuration reloads

GoCron watches the config file and applies changes without a restart. Most settings are read at the point of use, so a save is enough — the log prints a single `Configuration reloaded` line with the resulting job and schedule counts.

Applied on reload:

- `log_level` — including turning request logging on with `debug`
- `time_zone` — schedules move to the new zone
- `jobs` and `job_defaults` — the scheduler is rebuilt; in-flight runs finish first
- `execution.parallel` — read when a run starts
- `delete_runs_after_days`, `healthcheck`, `terminal`
- `server.cors.allow_origins`, `server.rate_limit`, `server.trusted_proxies`
- `auth.oidc` — including `enabled`; changing `issuer_url` or `client_id` re-runs discovery on the next login

Requires a restart:

- `server.address` and `server.port` — the listener is bound once
- `db.location` and `db.name` — the database connection is opened once
- `software` — installation runs at startup

`GC_` environment overrides are read at startup only, so they also require a restart.

## Database location

SQLite data is stored next to the config file by default. Override with `db.location` (absolute, or relative to the config file) and `db.name` (default `db.sqlite`).

## Single sign-on (OIDC)

GoCron can require a login for the UI and API using any OpenID Connect provider, and is tested against [Pocket-ID](https://github.com/pocket-id/pocket-id).

Set up:

1. Create an OIDC client in your provider. Its callback URL is the address you open GoCron with, followed by `/api/auth/callback` — `https://gocron.example.com/api/auth/callback`, or with the port when nothing terminates TLS on 443: `https://gocron.example.com:8156/api/auth/callback`.
2. Copy the client ID and secret the provider generates.
3. Enable it in the config:

```yaml
auth:
  oidc:
    enabled: true
    issuer_url: 'https://id.example.com'
    client_id: 'gocron'
    client_secret: 'change-me'
```

| Setting                       | Default | Description                                                                                                                                           |
| ----------------------------- | ------- | ----------------------------------------------------------------------------------------------------------------------------------------------------- |
| `enabled`                     | `false` | Require a login for the UI and API.                                                                                                                   |
| `issuer_url`                  | —       | The provider's issuer. Must match the `iss` claim exactly, with no trailing `/`.                                                                      |
| `client_id` / `client_secret` | —       | Credentials issued by the provider.                                                                                                                   |
| `session_ttl`                 | `4h`    | Session lifetime; active sessions renew once less than half remains.                                                                                  |
| `cookie_secure`               | `false` | Set to `true` when GoCron is served over HTTPS. Left `false` over HTTPS, the browser drops the session cookie and bounces you back to the login page. |

**Discovery** — The authorization, token, and JWKS endpoints come from the provider's `.well-known/openid-configuration`, so only the issuer needs configuring; `RS256` is assumed when the provider advertises no signing algorithm. Discovery is warmed in the background at startup, so the first login does not wait for the round trip. An unreachable provider is retried on the next login attempt — failures are never cached, so a provider that recovers needs no restart — and a login during the outage bounces back to `/login?error=unavailable` rather than `401`, so it is not mistaken for bad credentials.

**Login flow** — Authorization code grant with PKCE and `state`. Unauthenticated requests redirect to `/login`, a dedicated sign-in page showing a provider button and a human-readable error when an attempt fails (`rejected` by the provider, `expired` state cookie, `unavailable` provider, `failed` exchange). The button hits `/api/auth/login`, which redirects to the provider; the provider returns to `/api/auth/callback`, which sets a signed JWT session cookie and redirects to the app — or to the page you originally requested, which is carried through the handshake in the state cookie. Only the `openid` scope is requested, and the session is keyed on the ID token's `sub` claim, so GoCron never needs the user's email address.

**Session** — The session is a stateless HS256 JWT (`sub`, `iat`, `exp`) stored in an HttpOnly cookie and valid for `session_ttl`. When less than half of the TTL remains, an authenticated request re-signs the cookie with a fresh expiry, so an active user stays signed in. The signing key is derived from `client_secret`, so rotating the client secret signs everyone out. GoCron keeps no session table.

**Logout** — Clears the session cookie. Because the session is stateless there is no server-side revocation: a copy of the cookie stays valid until it expires, and `client_secret` rotation is the way to invalidate all sessions immediately. There is no redirect to the provider's `end_session_endpoint`.

Use `GC_AUTH_OIDC_CLIENT_SECRET` to keep the secret out of the config file; see [Secrets](security.md#secrets). All `auth.oidc.*` settings apply on config reload without a restart; changing `client_secret` signs everyone out because existing cookies no longer verify.
