# Observability Review, Design & Mutating Commands

## Reading a dashboard
`datadog dashboards read <id or link> --md` (`--var env=staging`, `--since 1d`):
describes every widget, its queries, and problems (failing queries, no data +
reason, always 0, unreadable charts, hardcoded filters) with JSON paths.

## Auditing monitors ("Are our monitors any good?")
`datadog monitors review --md` (`--service <svc>`, `--tag team:<t>`, or IDs):
evaluates every monitor over 30 days into *to fix*, *worth a look*, and *to tidy*.
Each finding includes a `fix` command (`datadog monitors edit <id> --option k=v`
or `--threshold name=v`). Present grouped by severity; apply none without a yes.

## Coverage gaps ("What's missing?")
1. `datadog coverage --md` (production by default; `--since 7d`): compares APM
   traffic & error logs against monitors, SLOs, and owners, proposing queries
   built from the service's real metrics.
2. `datadog monitors review --md` + `datadog dashboards read <id> --problems --md`.

## FinOps / Cost audit ("Why is our Datadog bill high?")
`datadog finops --since 24h --months 2 --md` (alias `costs`):
correlates estimated USD cost by product + projected month-end run-rate, top
services by log volume & info/debug noise %, top custom metrics by active
series/hour (cardinality spikes), top APM span services, and missing
`datadog.estimated_usage.*` guardrail monitors with ready-to-run
`datadog monitors create --dry-run` commands. Follow up on noisy services with
`datadog logs patterns "service:<svc> status:info" --since 1h --md` and on
spiky custom metrics with `datadog metrics tags <metric>`.

## Designing a better dashboard or monitor
1. Discover real metrics and tag cardinality:
   `datadog metrics search "<part>"` → `datadog metrics tags <metric>` →
   `datadog metrics describe "<query>" --since 7d`.
2. Set thresholds from 7-day p95/max data, not guesses.
3. Start from `datadog dashboards export <id> -o draft.json` (or write new JSON):
   top note, `$env`/`$service` template vars, golden signals first, markers at
   thresholds, top lists instead of 50-line spaghetti charts.
4. Validate against live data: `datadog dashboards read --file draft.json --problems`.
5. Preview live with the user: `! datadog ui --file draft.json` (auto-reloads on save).
6. After explicit approval: `datadog dashboards create --file draft.json`.

## Commands that mutate Datadog (ALWAYS ask first)

| Command | Effect |
|---|---|
| `monitors mute <id> [-d 1h]` · `unmute <id>` | Silence a monitor (always suggest a duration + reason) |
| `batch mute/unmute` | Many monitors at once (preview with `--dry-run` first) |
| `downtimes schedule --scope … --duration …` · `cancel <id>` | Scheduled silences |
| `hosts mute/unmute` | Silence a host |
| `monitors create/edit/import/delete` | Change monitors (`create --dry-run` previews) |
| `dashboards create/update/clone/import/delete` | Change dashboards (`create/update --dry-run` previews diff) |
| `notebooks create --name … --from-md <file\|->` | Publish a markdown report as a Datadog Notebook (`--dry-run` previews) |
| `incidents create/update` | Declare or update an incident |
| `events post` · `deploy` | Post an event (`deploy --dry-run` previews) |
| `synthetics trigger` | Run synthetic tests now |
| `tags add/set/rm` | Change host tags |
| `integrations gcp … set/clear` | Change integration filters |
| `api -X POST/PUT/PATCH/DELETE …` | Raw API write (asks to confirm; `--yes` skips) |
| `setup`, `logout`, `profile`, `config set` | Local config: the user's call |

Never delete anything unless the user asks for that specific deletion.
