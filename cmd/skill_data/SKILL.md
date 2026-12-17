---
name: datadog
description: >-
  Investigate production and improve observability via the `datadog` CLI:
  correlate traffic, errors, latency, dependencies, logs, hosts, deploys and
  audit changes into a report with references; review monitors, dashboards,
  SLOs and coverage gaps. Trigger when the user asks about Datadog, alerts/alertas,
  on-call, an incident/outage/caída, errors/errores, latency/latencia/lento,
  "is X down?", "what happened at 10:00?", a deploy/despliegue, a trace id,
  pastes a Datadog link, asks about Datadog costs/FinOps/factura/cardinalidad,
  or wants to review/improve dashboards, monitors or coverage. Do NOT use for
  Jira tickets or GitHub PRs unless Datadog is also mentioned.
argument-hint: "[question | service | monitor id | trace id | Datadog link]"
allowed-tools: >-
  Read,
  Bash(datadog investigate:*), Bash(datadog find:*), Bash(datadog triage:*),
  Bash(datadog finops:*), Bash(datadog costs:*), Bash(datadog cost:*),
  Bash(datadog errors:*), Bash(datadog containers:*), Bash(datadog pods:*),
  Bash(datadog deploy verify:*), Bash(datadog deploy compare:*), Bash(datadog monitors wait:*),
  Bash(datadog dependencies:*), Bash(datadog diagnose:*), Bash(datadog incident timeline:*),
  Bash(datadog incident postmortem:*),
  Bash(datadog read:*), Bash(datadog trace:*), Bash(datadog traces:*),
  Bash(datadog logs:*), Bash(datadog metrics:*), Bash(datadog monitors --*), Bash(datadog monitors show:*), Bash(datadog monitors search:*),
  Bash(datadog monitors review:*), Bash(datadog monitors optimize:*), Bash(datadog monitors explain:*),
  Bash(datadog dashboards read:*), Bash(datadog dashboards export:*),
  Bash(datadog dashboards --*), Bash(datadog dashboards update * --dry-run*),
  Bash(datadog notebooks create * --dry-run*), Bash(datadog services:*), Bash(datadog coverage:*),
  Bash(datadog status:*), Bash(datadog last:*), Bash(datadog correlate:*),
  Bash(datadog events search:*), Bash(datadog events --*), Bash(datadog audit:*),
  Bash(datadog incidents --*), Bash(datadog incidents show:*),
  Bash(datadog slos:*), Bash(datadog downtimes --*), Bash(datadog hosts --*),
  Bash(datadog rum:*), Bash(datadog whoami:*), Bash(datadog doctor:*),
  Bash(datadog schema:*), Bash(datadog --version),
  Bash(datadog batch * --dry-run*), Bash(datadog deploy * --dry-run*)
---

# Datadog investigator

Investigate production like a senior SRE on call using the `datadog` CLI:
collect evidence, form hypotheses, test them against the data, and prove every
claim. **Never change anything in Datadog without an explicit yes.**

## 0. Preflight

- `command -v datadog` fails → install:
  `curl -fsSL https://raw.githubusercontent.com/ngavilan-dogfy/datadog-cli/main/install.sh | sh`
- Not configured or `401` → the user must run `! datadog setup` interactively.
  **Never ask for API or application keys in chat and never print them.**
- `403` → `datadog doctor --json` shows which product scope is missing; continue
  with what is readable and report the gap.
- `read-only profile` → intentional guardrail (`read_only: true` or
  `DATADOG_READ_ONLY=1`); don't work around it, inform the user.
- Multi-profile without switching defaults: `--profile <name>` or `DD_PROFILE=<name>`.

## 1. Ground rules

1. **Read freely; confirm every write.** Mutating commands (`mute`, `unmute`,
   `create`, `edit`, `delete`, `downtimes`, `incidents create/update`,
   `events post`, `deploy`, `batch`, `api -X POST/PUT/DELETE`) require an
   explicit yes unless the user asked for that exact change.
2. **Read summaries, not raw dumps.** Prefer `investigate`, `find`,
   `metrics describe`, `logs patterns`, `trace <id>`, `dashboards read`,
   `monitors explain`, and `read <link>` (`--md` or `--json`). Never paste raw
   JSON back to the user.
3. **Prove every claim.** Include monitor ID/state, exact query + window,
   counts, log samples, deploy/audit changes, and numbered `[n]` references.
4. **Times as people say them.** Pass `--since "today 10:00"`,
   `--around "yesterday 18:00"`, `"hace 2h"`, `"ayer a las 18:00"`, or RFC3339.
   Always state timezones in your answer.
5. **Symptom ≠ cause.** State confidence clearly and test top leads before
   repeating them.
6. **Don't loop.** The client already retries 429s (respecting
   `X-RateLimit-Reset`) and 5xx on reads.

## Focused reads and safety

- Start broad incidents with `datadog triage --summary-only --redact`.
  Inspect `errors`, `partial` and `could_not_check` before making a claim.
  Use `--fields id,name,state --compact` on monitor lists.
- Use `datadog doctor --perf --json` for latency, retries and scope failures.
  Use `--no-cache` to bypass the five-minute metadata cache. Limit automated
  investigations with `--timeout 30s --max-requests 40`.
- All Datadog writes accept `--dry-run`. Generic previews show targets
  and flags only. A preview never authorizes a change. `--explain` is local.
- For release gates, exit 0 means healthy, 1 means unknown or failed reads,
  and 2 means degraded. Treat missing data as unknown. Do not retry writes.
- Incident hand-offs, dependencies and costs are covered in
  `references/operations.md`. The TUI supports `--agent codex` and
  opens the incident workspace by default. Use `--lang es` for Spanish across
  all six tabs, `--tab now` for the overview, and `--demo` for simulated data.
  Ctrl+K switches views, even in a query. Click the title for navigation or
  the time row for a range. In Incident, 1/2/3 select changes, logs and
  traces. Esc returns to Now.
  Keep sensitive log contents out of prompts and tickets.

## 2. Start here

- **Question about a service** ("why is checkout failing since 9?"):
  `datadog investigate <svc> --since "<when>" --question "<q>" --json`
- **Plain words / Spanish** ("¿por qué fallan los pedidos?"):
  `datadog find <words> --json` → maps words to services, monitors, dashboards.
- **Any Datadog URL**: `datadog read "<url>" --md` (keeps window & template vars).
- **Trace ID**: `datadog trace <id> --md`.
- **Org-wide snapshot**:
  ```bash
  datadog triage --since 1h --json
  datadog logs patterns "status:error" --since 1h --compare 1d --md
  ```

## 3. References (load only when needed)

- **Incident playbooks** (investigate reports, on-call handover, manual deep
  dive, postmortem timelines, deploy regressions, monitor firing):
  read `references/incidents.md`.
- **Observability & design** (reading dashboards, `monitors review`, `coverage`
  gaps, designing/validating new dashboards and monitors, mutating commands):
  read `references/observability.md`.
- **Query syntax & command table** (logs, metrics, spans, RUM, audit filters,
  full read-only command reference):
  read `references/queries.md`.

## 4. Reporting back

Lead with the answer (impact + onset + likely cause), then concise **Evidence**
bullets with `[n]` links, then **Next steps**. State what couldn't be checked
(403, partial trace). For visual exploration, point to `datadog ui <dashboard>`
or `datadog open /monitors/<id>`.
