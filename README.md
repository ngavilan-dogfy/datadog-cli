<h1 align="center">datadog</h1>

<p align="center"><strong>Datadog in your terminal — for you, your scripts and your AI agents.</strong><br>
A fast terminal UI that draws dashboards the way Datadog does, and a CLI built for automation: a stable output contract on every command, and commands that read Datadog into facts an agent can reason about.</p>

<p align="center">
  <a href="https://github.com/ngavilan-dogfy/datadog-cli/releases/latest"><img src="https://img.shields.io/github/v/release/ngavilan-dogfy/datadog-cli?style=flat-square&color=632ca6&label=release" alt="Latest release"></a>
  <a href="https://github.com/ngavilan-dogfy/datadog-cli/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/ngavilan-dogfy/datadog-cli/ci.yml?style=flat-square&label=tests" alt="Tests"></a>
  <img src="https://img.shields.io/github/go-mod/go-version/ngavilan-dogfy/datadog-cli?style=flat-square&label=go" alt="Go version">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-green?style=flat-square" alt="MIT license"></a>
</p>

<p align="center">
  <img src="assets/dashboard.png" alt="A Datadog dashboard drawn in the terminal: query values, time series, stacked error bars, a top list and a change widget" width="860">
</p>

| For you | For scripts | For agents |
|---|---|---|
| `datadog ui`: your dashboards on Datadog's grid, monitors grouped by state, logs that tail live and a metrics explorer, refreshing on their own. | One output contract everywhere: tables in a terminal, TSV in a pipe, JSON with `--json`, errors on stderr, a non-zero exit on failure. | Questions in plain words: `datadog investigate checkout` correlates everything into a report with references. Commands that read Datadog into facts — any link, a trace, a chart, a dashboard, thousands of logs — and a Claude Code skill that knows when to use each. |

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/ngavilan-dogfy/datadog-cli/main/install.sh | sh
```

The installer picks the build for your OS and CPU, verifies it against the release's `checksums.txt`, and installs it to `~/.local/bin` without sudo. It then offers — never assumes — to add that folder to your `PATH`, to install the `/datadog` skill if you use Claude Code, and to run `datadog setup`. Running it again updates in place.

No keys yet? `datadog ui --demo` opens a made-up web store whose checkout is having a bad afternoon. Nothing leaves your machine.

<details>
<summary><strong>Other ways to install, and uninstalling</strong></summary>

- **A specific version or folder**: `curl -fsSL …/install.sh | DATADOG_VERSION=v1.2.0 DATADOG_INSTALL_DIR=~/bin sh`. `DATADOG_NO_SETUP=1`, `DATADOG_NO_SKILL=1` and `DATADOG_NO_MODIFY_PATH=1` keep it from asking.
- **With Go** (1.25+): `go install github.com/ngavilan-dogfy/datadog-cli/cmd/datadog@latest`
- **By hand**: download `datadog-<os>-<arch>` from the [latest release](https://github.com/ngavilan-dogfy/datadog-cli/releases/latest), check it against `checksums.txt`, make it executable and put it on your `PATH`. On Windows: `datadog-windows-amd64.exe`.
- **From source**: `make install` builds and copies it to `~/.local/bin`.
- **Uninstall**: `rm ~/.local/bin/datadog`; `rm -rf ~/.config/datadog-cli` also removes your profiles and keys; `datadog skill remove` removes the Claude Code skill.

</details>

## Set up

```bash
datadog setup
```

<p align="center"><img src="assets/setup.gif" alt="datadog setup: the site, then each key taken from the clipboard after clicking Copy in Datadog, then the extras" width="720"></p>

Setup takes about a minute and checks every answer against Datadog before moving on:

1. **Site** — pick your region, or paste any Datadog link and the site is read from it.
2. **API key** — setup opens the right settings page and says what to click. Click **Copy** on a key and setup takes it from the clipboard; there is nothing to paste. A key that belongs to another region is caught and the right site is offered. Without admin rights, it tells you what to ask an admin for.
3. **Application key** — the same, on your personal settings, where anyone can create one. Setup reports whose key it is and which products it can read, so a scoped key doesn't fail silently later.
4. **Extras** — the chart style your font can draw, whether this profile may change things in Datadog or only read, and the Claude Code skill.

Nothing is saved until the end. Keys are written to `~/.config/datadog-cli/profiles/<profile>.yaml`, readable only by you, and cleared from the clipboard once saved. `datadog doctor` re-checks everything and prints a fix for each problem it finds.

In CI and containers there is nothing to set up: `DD_API_KEY`, `DD_APP_KEY` and `DD_SITE` are enough.

## The terminal UI

Open `datadog ui` to investigate an incident or `datadog ui --demo` to try the same workspace offline. Use `datadog ui --tab now` for the organization overview. The visible tab loads first. Now and Monitors share a short-lived snapshot.

All six tabs share a header, time or scope row, selection list, detail area and shortcuts. Press `Ctrl+K` or click the title to jump between tabs, even while typing. Click the time row to choose a range. Use ↑/↓ or the mouse to select an item and Enter to open it. Below 56 columns, the detail takes the full width. Open dashboards show a widget index from 110 columns and hide it in zoom.

Use `--lang es` or `--lang en` for the TUI, or set `DATADOG_UI_LANG`. The existing `incident_language` preference in `~/.config/datadog-cli/ui.json` applies to every tab. Datadog names, queries and messages retain their source language.

![Incident workspace with priority-sorted services, three time-series strips and recent changes, shown in Spanish with simulated data](assets/incident.png)

| | |
|---|---|
| **Now** — is anything wrong right now? What's alerting, open incidents, SLOs at risk, which services are logging errors and what changed recently, with repeated events folded into one line. | <img src="assets/now.png" width="420" alt="The Now tab"> |
| **Dashboard library** — filter by title, ID or author. Pause on a dashboard to preview its variables and contents. Widget queries start when you open it. | <img src="assets/dashboard-list.png" width="420" alt="Dashboard library and preview"> |
| **Dashboards** — laid out on Datadog's 12-column grid: time series, query values, top lists, change widgets, notes, groups, log streams and monitor summaries, with template variables (`v`) and one time range for all of them (`t`). | <img src="assets/dashboard.png" width="420" alt="A dashboard"> |
| **Zoom** — `⏎` on a widget fills the screen; `←` `→` move a cursor that reads exact values, and the queries are listed below. | <img src="assets/zoom.png" width="420" alt="A zoomed chart with its cursor"> |
| **Monitors** — grouped by state, P1 first. Select a monitor to preview its thresholds, owner, query and message. | <img src="assets/monitors.png" width="420" alt="Monitor selection and preview"> |
| **Monitor details** — a monitor's page charts what it watches against its thresholds, lists its groups and renders the message as it reads in the current state. `m` mutes for a while, `u` unmutes. | <img src="assets/monitor.png" width="420" alt="A monitor and its thresholds"> |
| **Logs** — volume by status over time, the matching lines, and a detail view with every attribute and the stack trace. `L` tails live, `s` narrows to the log's service. | <img src="assets/logs.png" width="420" alt="Logs with the volume histogram"> |
| **Metrics** — select a preset or type a metric (`Tab` completes). Use ↑/↓ to select a series, ←/→ to inspect a value, then change the space aggregation with `a` and the grouping with `b`. | <img src="assets/metrics.png" width="420" alt="The metrics explorer"> |

### Incident workspace

```sh
datadog ui --tab incident --service checkout --env prod --agent codex
datadog ui --on-call --team platform
datadog ui --trace 8202096045573558039
```

**Incident** opens by default. Click a service in the left rail or use ↑/↓. Choose `1` Changes, `2` Logs or `3` Traces on the right, or click the corresponding view. `Esc` opens Now, where the normal 1–6 tab shortcuts apply. Press `6` to return.

The roster uses the most severe matching monitor and shows its priority. The three plots share a time range and have independent scales. They show HTTP p95 latency, error rate and request volume. The numbers show the mean bucket p95, aligned error rate and requests per second, with baseline values underneath. Gaps remain unmeasured. The service list uses catalog entries and tagged monitors. Enter a service with `F` if it is missing. Move between services with ↑/↓ and between changes, logs, traces and split mode with ←/→. Press `b` to compare against yesterday, last week, the preceding window or a matching deploy. The pre-deploy comparison uses equal windows around the event. Use `J`/`K` to scroll, `T` for a trace ID, and `s` for metrics beside logs. Indexed trace samples can be incomplete.

`F` accepts space-separated tags such as `service:api env:prod team:web`. The scope filters matching monitors, SLOs, logs and metric queries, and fills matching dashboard template variables. Organization-wide incidents and change feeds on Now remain global. Dashboard widgets without a matching variable retain their own scope. `W` toggles on-call mode. Now can refresh every 15 seconds and Incident every 20 seconds. A failed live log read pauses the stream and shows the error.

`*` toggles a favorite on a log or metric query and `H` recalls it. Favorites are saved to the user config directory by site and profile. Query history stays in memory unless you opt in to `--save-history`. Keep secrets out of queries. In demo mode favorites are ephemeral and agent hand-offs are disabled.

`:` or `Ctrl+K` jumps anywhere; `o` opens what you're looking at in Datadog; on a monitor or a log, `C` hands it to Claude Code or Codex (`--agent codex`) with the commands to dig further. `datadog ui <dashboard-id or link>` opens a dashboard directly, and `datadog ui --file draft.json` previews a dashboard that doesn't exist yet, reloading it every time the file is saved.

Charts are drawn with braille dots, which are finer, or with blocks, which work in any font. `B` switches between them and the choice is remembered.

<details>
<summary><strong>Keyboard reference</strong></summary>

| Key | Where | Action |
|---|---|---|
| `Tab` | main screens outside text entry | Cycle through tabs. In an open dashboard, cycle through widgets. |
| `1`–`3`, `Esc` | Incident | Changes, logs, traces, or return to Now |
| `1`–`6` | other screens | Switch tabs |
| `F` / `W` | anywhere outside text entry | Scope / on-call |
| `*` / `H` | logs, metrics | Favorite / history |
| `b` / `s` / `T` | Incident | Compare / split / trace ID |
| `Ctrl+K` / `:` | outside dialogs | Jump to a dashboard, monitor or tab. Use `Ctrl+K` while editing a query. |
| `t` | everywhere | Time range |
| `B` | everywhere | Braille or block charts |
| `?` | everywhere | Every key for the current screen |
| `q` / `Esc` | everywhere | Back, or quit |
| `h` `j` `k` `l` / arrows | dashboard | Move between widgets |
| `⏎` | dashboard | Zoom a widget, fold a group |
| `v` | dashboard | Template variables |
| `c` / `+` `-` | dashboard | Fold every group / denser or roomier layout |
| `←` `→`, `H` `L` | zoomed chart | Move the cursor, jump further |
| `m` / `u` | monitors | Mute for a while / unmute |
| `/` | lists, logs, metrics | Filter, or edit the query |
| `L` / `s` / `n` | logs | Live tail / only this service / load more |
| `a` / `b` | metrics | Space aggregation / group by |
| `C` | monitor, log | Launch the selected agent, or copy its command |
| `o` | anywhere | Open in Datadog |

</details>

## Asking it questions

People ask *why is checkout failing since this morning?*, not `sum:trace.http.request.errors{service:checkout}`. Three commands start from the question and do the correlating:

```console
$ datadog investigate checkout --since "today 09:00" --question "why is checkout failing since this morning?"
 Investigation · checkout (env:prod) · Sep 24 09:00 → 11:00 CEST
 status: degraded · started 09:30 · compared with 1d before (Sep 23 09:00 → 11:00 CEST)

 Summary
   checkout: errors ×37.7 at 09:30 (0.2% → 7.5% of requests); error logs ×33.3 (5,000, 1d before: 150). Most
   likely (high confidence): a change 5 min before it started: checkout: new instance web-3 (deploy, restart
   or scale-out). "checkout error rate" alerted 20 min after it started.

 Timeline (CEST)
   09:25  deploy   checkout: new instance web-3 (deploy, restart or scale-out) [4]
   09:30  logs     checkout: new error "payment authorization timed out after <num>ms" first logged [6]
   09:30  onset    checkout: errors ×37.7 at 09:30 (0.2% → 7.5% of requests); error logs ×33.3 (5,000, 1d
                   before: 150)
   09:50  alert    monitor "checkout error rate" OK → Alert [7]

 Leads
   1. [high] A change 5 min before it started: checkout: new instance web-3 (deploy, restart or scale-out) [4]
      + checkout: new instance web-3 (deploy, restart or scale-out) at 09:25, and the trouble started at 09:30
   2. [high] The failure says: "payment authorization timed out after <num>ms" [6]
   3. [medium] It's one endpoint: POST /orders [3]
 …
```

| `datadog …` | What it answers |
|---|---|
| `find <words…>` | What are these words in Datadog? The services, endpoints, operations, monitors, dashboards, SLOs, incidents, metrics and hosts they match, best first, each with the command that reads it. Ask as you'd ask a person, in English or Spanish: `datadog find "¿por qué fallan los pedidos?"` finds the orders endpoints. Typos, plurals and accents are fine. |
| `investigate <service>` | Why is it failing — or is it? Traffic, errors and latency against the day before (the week before for longer windows); when it started; the endpoints and dependencies behind it; error logs that are new or grew; the process and its hosts (event loop, GC, CPU, memory); and everything that changed before it: new instances and versions, deploys, resource and configuration changes, alerts. Then leads ranked by confidence with the evidence for and against, what was checked and found normal, what couldn't be checked, the monitors that would have caught it sooner, and the next commands to run. A service name, an endpoint (`--resource`) or the question itself (`datadog investigate "why are payments failing?"`) all work. |
| `monitors review` | Are the monitors any good? Each monitor next to what it did in the last 30 days: the ones that notify no one, sit in Alert or No Data for days, watch a floor but go quiet when traffic stops completely, flap, never remind, judge cloud metrics before they arrive, never came close to their threshold, were made from a template and never filled in, or are muted with no end. Each finding comes with the `datadog monitors edit` command that fixes it. |
| `events search <query>` | What changed, what fired? Monitor transitions, deploys and resource changes (a new Cloud Run revision, a configuration change), in one list. |

**Times as people say them.** Every analysis command takes `--since 2h`, `--since yesterday`, `--from "yesterday 18:00" --to "today 09:00"` or `--around "today 09:40" --window 1h`, in English or Spanish (`"ayer a las 18:00"`, `"hace 2h"`, `"el lunes"`).

**Reports with references.** `--md` writes a report for a ticket or a thread; `--json` gives an agent every fact. Each claim cites a numbered reference: a link to the exact Datadog view, with the same window and the query behind it. `datadog read <link>` reads any reference back, so an agent can check a claim before repeating it.

**Improvements, not changes.** `investigate` suggests the monitors that were missing or late, and `monitors review` proposes fixes as commands:

```console
$ datadog monitors review --service checkout
 Monitors review · the monitors of checkout · Aug 28 14:00 → Sep 27 14:00 CEST
 5 monitors · 6 alerts in the window · 2 to fix · 1 worth a look · 1 to tidy · 1 fine

 To fix
   ✗ [P1] checkout traffic below 100 requests/15m #119 · OK · 0 alerts · data 2400–38k over 7d
     Watches a floor, but goes quiet when there's nothing at all — when requests (or whatever it counts) stop
       completely the metric disappears instead of reaching zero: the monitor sees no data and tells no one —
       the worst outage looks like silence
       fix:   datadog monitors edit 119 --option on_missing_data=show_and_notify_no_data

 Worth a look
   ! checkout p95 latency #204 · OK · 6 alerts (18 min alerting)
     Flaps: 6 alerts in 30d, 6 over within 15 minutes — an alert that's over before anyone looks is noise; a
       recovery threshold short of the alert one, or a longer window, waits until it's real
       fix:   datadog monitors edit 204 --threshold critical_recovery=0.64
       check: datadog monitors explain 204 --since 7d
 …
```

Nothing changes until the command runs: `monitors edit --option key=value` and `--threshold name=value` change one setting and keep the rest.

## Reading Datadog, for agents

An agent can't look at a chart, and raw time series or log dumps are large, noisy and easy to misread. These commands do the reading and return facts that can be quoted, at a fraction of the size. Each one takes `--md` (for a prompt) and `--json` (with the numbers).

```console
$ datadog metrics describe "p95:trace.http.request{service:checkout}" --compare 1d
p95:trace.http.request{service:checkout} · May 19 06:00 → 10:00 CEST
  service:checkout: ~120ms; rose to ~480ms at 09:38 (×4); last 450ms · vs 1d before: ×3.1

$ datadog logs patterns "service:checkout status:error" --compare 1d
    ≈COUNT   SHARE  VS 1D   SERVICE   LEVEL  LAST    PATTERN
     4,321   35.0%  new     checkout  error  09:58   authorize timed out after <num>ms
       912    7.4%  ×1.1    checkout  error  09:57   card declined for customer <*>
```

| `datadog …` | What it answers |
|---|---|
| `read <link>` | What does this link show? Dashboards, monitors, traces, log and trace searches, APM services, metrics, incidents and SLOs, read with the link's time window and template variables. |
| `trace <id>` | Where did this request spend its time, and what failed? The span tree as a waterfall, the critical path, each span's own time, repeated calls (N+1), the deepest error and the logs written during the request. |
| `metrics describe <query>` | What did this metric do? Its usual level, when it changed and by how much, peaks, gaps and where it ends — optionally against the same window a day or a week earlier. Counts treat missing intervals as zero. |
| `logs patterns <query>` | What is being logged? Messages folded into templates, with estimated counts, first and last seen, and a real example. `--compare 1d` marks the patterns that are new. |
| `dashboards read <id>` | What does this dashboard say, and what's wrong with it? Every widget described, plus failing queries, widgets without data (with the likely reason), charts that are always zero or unreadable, duplicates and filters that should be template variables. |
| `monitors explain <id>` | Why did this fire, or would it have? The monitor's data rolled up the way the monitor evaluates it, compared against its thresholds, with who it notifies and which groups aren't OK. |
| `coverage` | What isn't watched? Every service with traffic or error logs against the monitors, SLOs and owners that cover it, and the monitor that would close each gap, built from the service's own metrics. |
| `metrics tags <metric>` | What can I filter and group by? The tag values that actually exist, and how many series the metric has. |
| `api <path>` | Anything else: any API endpoint with your profile's keys, in the style of `gh api`. |

An empty metric query explains itself when it can: *env:prod isn't a value of env for trace.http.request (it has: production)*.

**Designing dashboards with an agent.** The agent learns the data (`metrics tags`, `metrics describe --since 7d`), writes the dashboard JSON, and validates it against real data with `datadog dashboards read --file draft.json --problems` until no widget fails or comes back empty. You watch it take shape in `datadog ui --file draft.json`, which reloads on every save. Only after your yes does it run `datadog dashboards create --file draft.json`.

### Agent skill (`/datadog`)

```bash
datadog skill install                    # installs for all detected agents
datadog skill install --target claude    # or: codex, cursor, antigravity, agents, all
```

Installs the `/datadog` skill (`SKILL.md` + `references/` for progressive disclosure: incident playbooks, observability reviews/design, and query syntax) with read-only auto-approval in Claude Code. The skill ships inside the binary and is refreshed automatically by `datadog update`. [AGENTS.md](AGENTS.md) is the same guidance for any other agent.

## Release checks and operations

```sh
datadog diagnose checkout --since 1h --json
datadog investigate checkout --jira PROJ-123 --md
datadog dependencies checkout --depth 3 --samples 2 --json
datadog deploy verify checkout --env prod --github-pr 456 --json
datadog deploy compare checkout --versions v2.4,v2.5 --env prod --since 2h --json
datadog incident timeline --since 2h --service checkout
datadog incident postmortem --id abc-123 --md
datadog monitors optimize --since 30d --service checkout --diff --dry-run
datadog finops optimize --since 30d --json
```

- **Diagnosis.** `diagnose` uses the investigation engine and adds structured dependencies, versions, traces and process/host changes in JSON. `--jira` reads a ticket with the local Jira CLI. `--github-pr` reads a PR via `gh` and looks for its commit in sampled deployments. Neither integration posts anything. A PR number uses the current repository. A full GitHub PR URL works from any directory.
- **Deployment verdicts.** Exit 0 means healthy, 1 means missing required signals or another error, and 2 means degraded. An observed regression takes precedence over unavailable evidence. The two-version comparison uses the same time range for both tagging cohorts. Choose the entry span with `--operation` (default `http.request`). Percentiles are averages of reported time buckets. The rate uses summed counts. Only observed values are reported. New errors are differences in samples of up to 100 logs per version. Container CPU and memory require associated tags. A p95 increase of at least 50% to 200 ms or higher, or an error-rate increase of one percentage point, flags a regression.
- **Dependencies and incidents.** Dependency counts and p95 refer to the indexed sample. Timelines include audit and event context. A postmortem is a local draft with unknowns and follow-ups, never an automatic root-cause claim or a published incident.
- **Monitor optimization.** The read-only replay compares matching metric series with a candidate threshold (`--adjust-pct`, default 10%). It reports duplicate queries and sampled threshold breaches. Notification counts can differ because of recovery rules, grouping, gaps and server-side rollups.
- **FinOps.** Volume estimates group indexed logs by service and catalog team. The previous window has the same length. At most 100 service buckets are requested. Supply your own variable contract rate with `--usd-per-million` for modeled USD. The default models removing 10% of low-severity logs, adjustable with `--reduce-pct`. This is a review scenario. No sampling policies or monitors are changed. Cost forecasts need billing permissions.

## Scripting

```sh
datadog doctor --perf --json
datadog monitors -n 10 --fields id,name,state --compact
datadog triage --since 15m --summary-only --redact
datadog logs "status:error" --all --deduplicate --jsonl --redact --gzip > errors.jsonl.gz
datadog investigate api --timeout 30s --max-requests 40 --summary-only
datadog monitors edit 123 --priority 2 --dry-run
datadog dashboards lint --file dashboard.json
```

Supported reads offer `--compact`, `--fields`, `--max-bytes`, `--redact` and `--gzip`, which imply JSON. Selection is at the top level, or per row in an array. Missing fields are null. The byte limit applies before gzip and counts line endings. JSONL can contain complete records preceding a failure, so check the exit code. Redaction masks common credentials, emails and IPv4 addresses. Review output before sharing. `schema --compact` lists paths, flag names and mutation capabilities. `--summary-only` on triage aggregates matching error logs instead of returning a sample.

Use `--explain` for a local plan. Every registered Datadog write accepts `--dry-run`. Commands with native previews build payloads or diffs and may make reads. Other previews show targets and arguments without executing the command or validating permissions. The HTTP client also blocks writes in read-only and preview mode.

`--timeout` limits the command context and `--max-requests` caps authenticated Datadog HTTP attempts per client, retries included. Metadata for dashboards, services and metric lookups is cached for five minutes under the OS user cache. Profile, site, credentials and query are part of the hashed cache identity. `--refresh` renews entries, `--no-cache` bypasses them and `--cache-ttl` changes the lifetime. Logs, spans and live status never use the disk cache. `doctor --perf` reports durations and authenticated API counters, with a separate site probe.


Every command follows the same contract, so scripts and agents can rely on it:

- **stdout carries data only.** In a terminal, colored tables and charts; when piped, tab-separated values with a header row; with `--json` (most commands), JSON and nothing else.
- **Failures** go to stderr and exit with status 1. With `--json`, errors use a single JSON record with `error`, `code` and an optional `http_status` on stderr.
- **Time** is accepted as RFC3339 (`2026-05-19T09:30:00Z`), epoch seconds/milliseconds, or as people say it (`yesterday 18:00`, `monday 9am`, `2h ago`, `ayer a las 18:00`, `hace 2h`), in local time; durations as `30m`, `2h`, `1d`. `NO_COLOR` is honored.
- **Retries** share a per-endpoint cooldown. The client retries 5xx only for reads and returns an error for cooldowns over 30 seconds. Writes are never replayed after an ambiguous failure.
- **Discovery**: `datadog schema` prints every command and flag as JSON, and marks the ones that change Datadog with `mutates: true`.

JSON field names are treated as a public interface: renaming or removing one is a breaking change and ships as a new major version.

Three commands exist mostly for automation: `datadog triage --json` (alerting monitors, incidents, SLOs at risk, error logs, events, audit changes, security signals, CI and downtimes, fetched concurrently into one document), `datadog services context <service> --json` (everything about one service) and `datadog read <link> --json`.

## Configuration

**Profiles.** `datadog setup --profile staging` creates a second profile; `datadog profile use staging` switches to it; `datadog profile ls` lists them. Pass `--profile staging` (or set `DD_PROFILE=staging`) on any command to target another profile without changing the global default.

| Variable | Effect |
|---|---|
| `DD_PROFILE` / `DATADOG_PROFILE` | Select a profile for this command without modifying `~/.config/datadog-cli/active`. |
| `DD_API_KEY`, `DD_APP_KEY` | Override the profile's keys. Together they're enough on their own, with no profile at all. |
| `DD_SITE` | Override the site: `eu`, `datadoghq.eu`, `us5`, `us5.datadoghq.com`, … |
| `DATADOG_READ_ONLY=1` | Refuse every command that would change Datadog, for this session. |
| `DATADOG_CHARTS=braille\|blocks` | Chart style in the UI, overriding the saved choice. |
| `DATADOG_NO_UPDATE_NOTIFIER=1` | Don't mention new releases after commands. |

**Read-only profiles.** With `read_only: true` in a profile (setup asks) or `DATADOG_READ_ONLY=1`, every mutating command — muting, creating or deleting monitors and dashboards, posting events, `api` requests that write — is refused before any request is made. It's a guard for agents and shared machines; for a guarantee enforced by Datadog itself, use an application key with read-only scopes.

| Path | Contents |
|---|---|
| `~/.config/datadog-cli/profiles/*.yaml` | Profiles: site and keys (mode 0600) |
| `~/.config/datadog-cli/active` | The active profile's name |
| `~/.config/datadog-cli/ui.json` | UI preferences (chart style) |
| `~/.config/datadog-cli/templates/` | Your monitor, dashboard and event templates (`--template`) |
| `<OS cache dir>/datadog-cli/` | The daily update check |

## Security and privacy

- Keys never leave your machine except to authenticate against your Datadog site. The CLI talks to your site's API and, for updates, to GitHub; there is no telemetry.
- The clipboard is read only while setup waits for a key, only values shaped like a key are taken, and the key is cleared from the clipboard once saved.
- Updates are verified against the release's SHA-256 checksums, and the new binary must run before it replaces the old one.

To report a vulnerability, see [SECURITY.md](SECURITY.md).

## Troubleshooting

`datadog doctor` checks the install, your `PATH`, the profile, both keys and what they can read, and prints a fix for each problem.

| You see | Do this |
|---|---|
| `command not found: datadog` | Open a new terminal. If it persists, add `export PATH="$HOME/.local/bin:$PATH"` to `~/.zshrc` or `~/.bashrc`. |
| `unauthorized (401)` | The keys are wrong or were revoked: run `datadog setup` again. |
| `forbidden (403)` | The application key can't read that product (a scoped key). `datadog doctor` lists what's missing. |
| `rate limited (429) by logs_public_search_api` | Datadog allows about three log searches per ten seconds. Prefer `logs patterns` and `logs aggregate` to paging through raw logs. |
| Braille charts look faint or show boxes | Your font has no braille glyphs: press `B` in the UI, or set `DATADOG_CHARTS=blocks`. |

## Updating

```bash
datadog update
```

Shows what's new, downloads the release for your machine, verifies its checksum and that it runs, and only then replaces the current binary; your settings are untouched. When a newer release exists, commands run in a terminal mention it after their output — checked in the background, at most once a day.

## Contributing

`make check` runs vet, the tests and a build. Releases are cut automatically from [Conventional Commits](https://www.conventionalcommits.org) on `main`. Start with [CONTRIBUTING.md](CONTRIBUTING.md); [ARCHITECTURE.md](ARCHITECTURE.md) maps the code and the decisions behind it.

## License

[MIT](LICENSE)
