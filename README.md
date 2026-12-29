<div align="center">

<img src="web/public/static/logo.webp" height="250px">

[![CI](https://github.com/flohoss/gocron/actions/workflows/ci.yaml/badge.svg)](https://github.com/flohoss/gocron/actions/workflows/ci.yaml)
[![Coverage](./coverage/coverage.svg)](https://github.com/flohoss/gocron/actions/workflows/ci.yaml)

[![RepoRanker](https://reporanker.com/badge/flohoss/gocron)](https://reporanker.com/repos/flohoss/gocron)

A self-hosted task scheduler built with Go and Vue.js. Define recurring jobs in a YAML file, run them on cron schedules, pass per-job environment variables, and manage everything through a web UI backed by SQLite.

</div>

## Table of Contents

- [Quick Start](#quick-start)
  - [NixOS](#nixos)
- [Features](#features)
- [Documentation](#documentation)
- [Screenshots](#screenshots)
- [Development](#development)
- [License](#license)

## Quick Start

Just run the container — GoCron creates a default config with example jobs on first start if none exists:

```sh
docker run -it --rm \
  --name gocron \
  -p 8156:8156 \
  -v ./config/:/app/config/ \
  ghcr.io/flohoss/gocron:latest
```

Open <http://localhost:8156> to view your jobs, trigger runs manually, and inspect logs. Edit `./config/config.yaml` to add your own jobs — changes are picked up automatically (no restart needed).

> **Security:** Authentication is disabled by default. Keep GoCron on a trusted network or configure OIDC and a TLS-terminating reverse proxy before exposing it to an untrusted network. See [Safety & security](docs/security.md).

Or with Docker Compose:

```yml
services:
  gocron:
    image: ghcr.io/flohoss/gocron:latest
    restart: always
    ports:
      - '8156:8156'
    volumes:
      - ./config/:/app/config/
```

Release tags use Calendar Versioning (`YYYY.MM.N`, e.g. `2026.12.1`). Tagged GitHub releases also include downloadable Linux binaries. Run `./gocron_<version>_linux_<arch> --version` to inspect the embedded version metadata.

### NixOS

GoCron is packaged in nixpkgs with a NixOS module. Enable the service and point it at a config file:

```nix
services.gocron = {
  enable = true;
  openFirewall = true;
  settings = {
    time_zone = "UTC";
    job_defaults.cron = "0 3 * * 0";
    jobs = [{
      name = "Hello World";
      commands = [ ''echo "Hello from GoCron"'' ];
    }];
  };
};
```

See the [package](https://search.nixos.org/packages?query=gocron) and [module options](https://search.nixos.org/options?query=gocron) on search.nixos.org for the full list of settings.

## One-Click Deploy

[![Deploy on RepoCloud](https://d16t0pc4846x52.cloudfront.net/deploylobe.svg)](https://repocloud.io/details/gocron/)

## Features

- **YAML-driven** — define jobs, cron schedules, and environment variables in one file.
- **Cron scheduling** — standard 5-field cron expressions, with opt-in parallel buckets.
- **Per-job environment variables** — each job gets its own env, with `${VAR}` expansion in commands. Job-specific values override defaults with the same key.
- **Default inheritance** — jobs inherit a default cron, timeout, retries, env vars, and pre/post commands from `job_defaults`.
- **Web UI** — view jobs, trigger runs, read logs, and use a sandboxed terminal (dark/light mode). The terminal can run commands with the environment of any configured job, and the job detail page links to the terminal with that job's environment preselected.
- **SQLite state** — run history and logs persist in a local SQLite database.
- **Health checks** — HTTP callbacks at job start, end, and failure for alerting.
- **Pre-installed backup tools** — optionally install restic, borgbackup, rclone, and more.
- **Reverse proxy support** — trust `X-Forwarded-For` from configured proxies for accurate client IPs.
- **Rate limiting & CORS** — optional per-IP request limits and configurable allowed origins.
- **Live updates** — job runs stream over Server-Sent Events without polling.
- **Single sign-on** — optional OIDC login for the UI and API. See [Single sign-on (OIDC)](docs/configuration.md#single-sign-on-oidc).

## Documentation

- [Configuration](docs/configuration.md) — job definitions, settings, environment overrides, reloads, proxies, and OIDC.
- [Operations](docs/operations.md) — scheduling behavior, failures, retries, shutdown, retention, and notifications.
- [Safety & security](docs/security.md) — command execution, terminal access, authentication, and secrets.

## Screenshots

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/jobs-dark.webp" />
    <img src="assets/jobs-light.webp" width="500" alt="Jobs overview" />
  </picture>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/job-dark.webp" />
    <img src="assets/job-light.webp" width="500" alt="Job runs and logs" />
  </picture>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/terminal-dark.webp" />
    <img src="assets/terminal-light.webp" width="500" alt="Terminal" />
  </picture>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/filter-dark.webp" />
    <img src="assets/filter-light.webp" width="500" alt="Job selection" />
  </picture>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/api-dark.webp" />
    <img src="assets/api-light.webp" width="500" alt="API documentation" />
  </picture>
</p>

## Development

All development workflows — tests, code generation, formatting, dependency updates, and automatic rebuild — are documented in [`AGENTS.md`](AGENTS.md).

## License

This project is licensed under the MIT License — see the [LICENSE](LICENSE) file for details.
