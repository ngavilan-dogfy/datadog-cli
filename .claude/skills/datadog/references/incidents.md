# Incident Investigation Playbooks

## 1. A question, answered with a report
1. **Map the words** if the service isn't exact: `datadog find <words> --json`;
   take the best match and state which one you chose.
2. **Investigate** over the user's window:
   ```bash
   datadog investigate checkout --since "today 09:00" --question "why is checkout failing?" --json
   datadog investigate checkout --resource "POST /orders" --around "yesterday 18:00" --window 1h --md
   ```
   Correlates traffic, errors, latency, dependencies, new/growing error log
   patterns, host/process vitals, deploys, audit changes, alerts and incidents.
3. **Verify top leads** before repeating them: run the lead's `verify` command,
   `datadog read "<ref url>"`, or follow `next_steps` (`datadog trace <id>`,
   `logs patterns --around <onset>`).
4. **Report**: answer first, then timeline, leads with confidence, what was
   ruled out, what couldn't be checked, and `[n]` reference links.
5. **Propose fixes** from `suggestions` and `datadog monitors review --service <svc>`
   as commands for user approval.

## 2. "What's going on?" (on-call check / handover)
1. `datadog triage --json` (check `downtimes_active` and `audit_changes` before
   calling an alert ignored).
2. For each relevant alerting monitor: `datadog monitors explain <id> --md`.
3. Report: what is on fire, what is noisy, what changed recently, and first step.

## 3. Manual deep dive ("Why is <service> slow / failing?")
1. `datadog services context <service> --since 1h --json`
2. Pinpoint onset vs baseline:
   ```bash
   datadog metrics describe "p95:trace.http.request{service:checkout,env:prod}" --since 6h --compare 1d
   datadog metrics describe "sum:trace.http.request.errors{service:checkout} by {resource_name}.as_count()" --since 2h --top 5
   ```
3. Group error logs:
   ```bash
   datadog logs patterns "service:checkout status:error" --since 1h --compare 1d --md
   datadog logs aggregate "service:checkout status:error" --groupby @http.status_code --minutes 60 --json
   ```
4. Follow one failing request end to end:
   ```bash
   datadog traces "service:checkout status:error" --minutes 60 -n 3 --json | jq -r '.[].trace_id'
   datadog trace <trace_id> --md
   ```
5. Check changes around onset:
   `datadog correlate --around <start> --window 30m --service checkout --json`
   `datadog audit --from <start-1h> --to <start> --json`
6. Check downstream dependency if traces/errors point one hop away.

## 4. "What happened at <time>?" (postmortem timeline)
1. `datadog triage --around <T> --window 30m --json` + `datadog correlate --around <T> --window 30m --json`.
2. `datadog incidents --json` → `datadog incidents show <id> --json`.
3. `datadog metrics describe "<metric>" --from <T-1h> --to <T+1h>` +
   `datadog logs patterns "status:error" --from <T-30m> --to <T+30m>`.
4. Write timeline in UTC and local time: first symptom, detection, actions,
   recovery (mark observed vs inferred).

## 5. "Did the deploy break it?"
1. Find deploy time via `datadog events search "deploy" --since 24h --json`.
2. `datadog metrics describe "<metric>" --from <deploy-2h> --to <deploy+2h> --compare 1d`.
3. `datadog logs patterns "service:<svc> status:error" --from <deploy> --to <deploy+1h> --compare 1h`
   (patterns marked `new` started with the deploy).

## 6. "Why did monitor <id> fire?" / SLO health
- `datadog monitors explain <id> --since 1d --md`
- `datadog audit --since 7d --query "@evt.name:Monitor" --json`
- `datadog monitors review <id> --md`
- SLOs: `datadog slos --query <service> --json` → `datadog slos show <id> --json`.
