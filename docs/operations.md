# Operations

Because GoCron executes shell commands on a schedule, it's important to understand how it handles failures, overlaps, and shutdowns.

## Concurrency and overlapping runs

GoCron runs jobs sequentially by default. When a run starts while another run is active, GoCron **skips** it instead of queuing it.

`execution.parallel` groups jobs into named buckets:

- Buckets run one after another in the order listed under `execution.parallel`.
- Jobs within the same bucket run concurrently.
- After all bucket groups, non-bucket jobs run sequentially.
- A job listed in more than one bucket runs once per run, in its first configured bucket.
- A run triggered while another run is active is skipped, not queued.

Each job keeps its own environment variables and run logs — each job's variables are passed directly to its own commands — so parallel runs cannot overwrite each other's environment.

## Missed schedules

GoCron uses standard cron semantics. If the container is down when a schedule fires, that run is **not** caught up on restart. There is no `@reboot` or missed-run replay.

## Time zones and DST

Set `time_zone` in the config; all schedules run in that time zone, and changing it is picked up on the next config reload. During a DST "spring forward" gap, a cron expression targeting the skipped hour will not fire. During "fall back", a target in the repeated hour may fire once or twice. Test schedules around DST transitions.

## Command timeouts

Set a per-job `timeout` (e.g. `30s`, `5m`) to abort any single command that runs longer than the given duration. A timed-out command counts as a failure. A `timeout` in `job_defaults` is inherited by jobs that don't set their own. If neither is set, commands run without a deadline.

## Retries

Set `retries` on a job to retry each failing command up to N additional times (N+1 total attempts). Retries apply **per-command**, not per-job, and are immediate (no backoff). A `retries` value in `job_defaults` is inherited by jobs that don't set their own.

## Fail-fast behavior

- `disable_fail_fast: false` (default) stops the job on the first failing command.
- `disable_fail_fast: true` continues running remaining commands even if one fails. The run is still marked as failed.

## Graceful shutdown

On `SIGTERM` or `SIGINT` (e.g. `docker stop` or `Ctrl+C`), GoCron:

1. Stops the scheduler — no new jobs start.
2. Cancels any running command — the command's process group receives `SIGKILL`.
3. Marks the interrupted run as **Canceled** in the database.

If the container is killed hard (`SIGKILL`, OOM, power loss), the graceful path doesn't run. On the next startup, any run still marked as `Running` is reset to `Canceled` automatically.

## Log retention

`delete_runs_after_days` controls how long run history (logs, exit status) is kept in SQLite. Set to `0` to retain forever. A daily cleanup job runs at midnight to prune old records.

The job detail page shows the five newest runs and loads older runs in pages as you scroll to the top. `GET /api/runs/{job_name}` accepts an optional `before` Unix-millisecond cursor and returns runs started before it.

## Failure notifications

Configure the `healthcheck` section to send HTTP callbacks around each run: a `start` ping before the run, a `failure` ping for every failed command, and an `end` ping only when the whole run succeeded. A single job triggered from the UI or API is pinged the same way, so one failed job can never be followed by a success callback. Each phase supports a URL, query params, and a JSON body. This is designed for [Gatus external endpoints with heartbeat](https://gatus.io/docs/monitoring-push-based) — Gatus marks the endpoint unhealthy if it stops receiving pings, and each ping's `success` param feeds its failure counters, so you're alerted both when a job fails and when it doesn't run at all.

```yaml
healthcheck:
  type: 'POST'
  authorization: 'Bearer token'
  start:
    url: https://twin.sh/health/api/v1/endpoints/backups_nightly/external
    params:
      success: true
  end:
    url: https://twin.sh/health/api/v1/endpoints/backups_nightly/external
    params:
      success: true
  failure:
    url: https://twin.sh/health/api/v1/endpoints/backups_nightly/external
    params:
      success: false
      error: 'Backup failed'
```

Alternatively, install `apprise` via the `software` list to push notifications from within a command. See [Software configuration](configuration.md#software).
