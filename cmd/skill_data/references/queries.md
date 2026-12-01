# Query Syntax & Read-Only Command Reference

## Query syntax

- **Logs** (`logs`, `logs patterns`, `logs aggregate`, `triage --query`):
  `service:checkout status:error env:prod` · attributes `@http.status_code:>=500`,
  `@duration:>2000000000` (nanoseconds) · negation `-@http.url_details.path:/health` ·
  wildcards `service:check*` · exact `"connection reset"` · OR `status:(error OR warn)`.
- **Metrics** (`metrics query`, `metrics describe`):
  `<space_aggr>:<metric>{<scope>} by {<tags>}` (e.g. `avg:system.cpu.user{env:prod} by {host}`).
  - Aggregators: `avg`, `sum`, `min`, `max`, `p50`/`p75`/`p90`/`p95`/`p99`.
  - Counts vs rates: `.as_count()` for totals per bucket, `.as_rate()` per second.
  - Error rate %: `sum:trace.http.request.errors{service:api}.as_count() / sum:trace.http.request.hits{service:api}.as_count() * 100`.
  - Discover tags/units: `datadog metrics tags <metric>`, `datadog metrics meta <metric> --json`.
  - Note: APM durations are in seconds; `@duration` in logs is in nanoseconds.
- **Spans** (`traces`): `service:api status:error`, `resource_name:"GET /orders"`, `@duration:>1s`.
- **RUM** (`rum`): `@type:error`, `@view.url_path:/checkout`, `--type view|session|action|resource|error|long_task`.
- **Audit** (`audit`): `-@asset.type:datadog_agent_configuration` hides agent config noise; `@evt.name:Monitor`; `@usr.email:<email>`.

## Read-only commands

| Command | Use |
|---|---|
| `datadog investigate <svc> --since "<when>" --json` | Correlated investigation: leads, evidence, references |
| `datadog find <words> --json` | Map plain words (EN/ES) to services, monitors, dashboards |
| `datadog monitors review [--service <s>] --md` | 30-day monitor audit with fix commands |
| `datadog events search "<q>" --since 1d --json` | Monitor transitions, deploys, resource changes |
| `datadog read "<link>" --md` | Read any Datadog URL with its window and variables |
| `datadog triage --json` | Org-wide parallel snapshot |
| `datadog services context <svc> --json` | One service: RED metrics, monitors, SLOs, deploys |
| `datadog trace <id> --md` | Distributed trace tree, critical path, errors, logs |
| `datadog metrics describe "<q>" --since 4h [--compare 1d]` | Series summary: levels, shifts, spikes, gaps |
| `datadog metrics tags <metric>` · `metrics search "<q>"` | Discover tag keys/values and metric names |
| `datadog logs patterns "<q>" --since 1h [--compare 1d]` | Fold logs into templates; marks new patterns |
| `datadog dashboards read <id or --file x.json> --md` | Every widget described + broken widget diagnostics |
| `datadog monitors explain <id> --md` | Monitor query, thresholds, groups, rolled-up data |
| `datadog coverage --md` | Per-service monitoring gaps + proposed queries |
| `datadog finops [--since 7d] [--months 3] --md` | Estimated USD costs, log/span noise, custom metric cardinality & cost-alert gaps |
| `datadog errors [--service S] [--since 24h] --md` | Grouped APM Error Tracking issues (exceptions, counts, status) |
| `datadog containers [--filter tags] --json` | Running containers/pods (image, tag, state, host) |
| `datadog deploy verify <svc> [--since 15m]` | Post-deploy health gate (exit 0 healthy, 2 degraded) |
| `datadog monitors wait <id> [--state OK]` | Block until monitor reaches target state (exit 0 ok, 2 timeout) |
| `datadog status --json` · `last --minutes 30 --json` | Alerting state · recent alerts & deploys |
| `datadog correlate --around <T> --window 20m --json` | All signals around a timestamp |
| `datadog api <path> [-q k=v] [-F k=v]` | Any Datadog endpoint (GET + search/aggregate POSTs are reads) |
| `datadog schema` | Full machine-readable CLI schema (`mutates: true` on writes) |
