# Safety & security

## Trust boundaries and permissions

- Commands run inside the container as the process user (root by default in the published image). Use the least-privileged user for jobs that touch sensitive data.
- The web UI terminal is gated by an allow-list (`terminal.allowed_commands` in the config). Do **not** set `allow_all_commands: true` in production.
- Selecting a job environment in the terminal executes the command with that job's variables (`job_defaults.envs` merged with the job's `envs`) via an optional `job_slug` form field on `POST /api/command`. It applies the same variables as a run of that job — including any secret values they expand.
- The terminal runs commands directly, without a shell: no pipes, globs, or `$(...)` substitution in allow-list mode. It expands `${VAR}` and `$VAR` in the command text before the allow-list check — from the selected job's environment (falling back to the gocron process environment), or from the process environment when no job is selected. Quoting is honored when splitting arguments (`'…'` also suppresses expansion, like a shell), so spaces inside quotes stay one argument and `sh -c '…'` scripts pass through verbatim. Each variable may expand to at most one allow-listed argument, so a variable cannot produce multiple arguments in allow-list mode; use `allow_all_commands: true` or an allow-listed `sh` entry for full shell syntax.
- Put GoCron behind single sign-on ([Single sign-on (OIDC)](configuration.md#single-sign-on-oidc)) and a TLS-terminating proxy when it is reachable from an untrusted network; without `auth.oidc.enabled` both the UI and the API are open to anyone who can reach the port.
- The working directory is the container's `/app`. Mount only the directories a job needs.

## Secrets

Do not store passwords, API tokens, or repository credentials in plaintext inside `config.yaml` or `envs` blocks. Prefer one of:

- **Docker secrets / Compose secrets** — mount a secrets file and reference it from the command, e.g. `restic -r $(cat /run/secrets/repo) backup /data`.
- **Environment files** — pass sensitive values via `docker run --env-file` or `environment:` in Compose, and reference them with `${VAR}` expansion in commands. For GoCron settings such as the OIDC client secret, use the `GC_` environment overrides described in [Configuration](configuration.md#environment-overrides-gc).

## Supply-chain considerations

Pre-installing backup tools (`restic`, `borgbackup`, `docker`, `podman`, etc.) increases the image's attack surface. List only the software you need and pin versions explicitly to avoid surprise upgrades on image rebuild.
