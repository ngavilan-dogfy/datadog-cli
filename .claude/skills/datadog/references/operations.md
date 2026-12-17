# Operational workflows

| Goal | Read-only example |
|---|---|
| Latency or errors | `datadog diagnose api --since 1h --json` |
| Read ticket context | `datadog investigate api --jira PROJ-123 --md` |
| Check a PR against deployments | `datadog deploy verify api --github-pr 42 --env prod --json` |
| Compare version cohorts | `datadog deploy compare api --versions v1,v2 --since 2h --json` |
| Inspect sampled dependencies | `datadog dependencies api --depth 3 --samples 2 --json` |
| Correlate changes | `datadog incident timeline --service api --since 2h` |
| Draft a postmortem locally | `datadog incident postmortem --id abc-123 --md` |
| Simulate thresholds | `datadog monitors optimize --since 30d --diff --dry-run` |
| Review costs and volumes | `datadog finops optimize --since 30d --json` |

Label trace counts and error patterns as samples. Threshold breaches are
estimates from historical points and can differ from notifications.
Missing billing scopes prevent a verified cost projection. Use the user's
actual rate for `--usd-per-million`. Keep savings conditional and separate
from the invoice. Do not publish a postmortem or change retention policies
without authorization.
