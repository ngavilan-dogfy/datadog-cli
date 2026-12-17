// Package testsite provides local deterministic Datadog responses for CLI
// and HTTP contract tests. It has no production credentials or network calls.
package testsite

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const monitor = `{"id":7,"name":"API latency","type":"metric alert","overall_state":"Alert","query":"avg(last_5m):avg:system.cpu.user{service:api} > 80","priority":2,"tags":["service:api","env:prod","team:web"],"creator":{"email":"sam@example.invalid","handle":"sam"},"options":{"thresholds":{"critical":80}},"state":{"groups":{"host:one":{"status":"Alert"}}}}`
const incident = `{"id":"i7","type":"incidents","attributes":{"title":"API latency","status":"active","severity":"SEV-2","created":"2026-03-05T12:00:00Z","detected":"2026-03-05T11:58:00Z","modified":"2026-03-05T12:10:00Z","commander_user":{"email":"sam@example.invalid"}}}`
const svc = `{"id":"api","attributes":{"schema":{"dd-service":"api","team":"web","tier":"1","description":"Example service","languages":["go"]}}}`
const slo = `{"id":"slo1","name":"API reliability","type":"metric","creator":{"email":"sam@example.invalid"},"tags":["service:api","team:web"],"overall_status":[{"status":"WARNING","sli_value":98.1,"target":99.9}]}`
const dash = `{"id":"abc-def-ghi","title":"API health","layout_type":"ordered","widgets":[{"id":1,"definition":{"type":"note","content":"On call"}},{"id":2,"definition":{"type":"timeseries","title":"CPU","requests":[{"q":"avg:system.cpu.user{*}"}]}}]}`
const logRow = `{"id":"test1","attributes":{"timestamp":"2026-03-05T12:00:00Z","message":"test failed for user@example.invalid","service":"api","status":"error","host":"one","tags":["env:prod"],"attributes":{"password":"hide-me"}}}`
const spans = `{"data":[{"id":"a","attributes":{"span_id":"1","trace_id":"8202096045573558039","start_timestamp":"2026-03-05T12:00:00Z","end_timestamp":"2026-03-05T12:00:01Z","service":"api","env":"prod","status":"error","operation_name":"http.request","resource_name":"GET /api","custom":{"duration":1000000000}}},{"id":"b","attributes":{"span_id":"2","parent_id":"1","trace_id":"8202096045573558039","service":"db","operation_name":"db.query","resource_name":"SELECT","start_timestamp":"2026-03-05T12:00:00.1Z","end_timestamp":"2026-03-05T12:00:00.3Z","custom":{"duration":200000000}}}]}`

func Serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	path := r.URL.Path
	body, _ := io.ReadAll(r.Body)
	payload := `{}`
	switch path {
	case "/api/v1/validate":
		payload = `{"valid":true}`
	case "/api/v2/current_user":
		payload = `{"data":{"id":"1","attributes":{"name":"Sam","email":"sam@example.invalid","handle":"sam"}}}`
	case "/api/v1/org":
		payload = `{"orgs":[{"name":"Demo"}]}`
	case "/api/v1/monitor":
		if r.Method == "POST" {
			payload = monitor
		} else {
			payload = "[" + monitor + "]"
		}
	case "/api/v1/monitor/7":
		payload = monitor
	case "/api/v1/monitor/search":
		payload = `{"monitors":[{"id":7,"name":"API latency","type":"metric alert","status":"Alert","tags":["service:api","env:prod"]}],"metadata":{"page":0,"page_count":1,"total_count":1}}`
	case "/api/v1/dashboard":
		if r.Method == "GET" {
			payload = `{"dashboards":[` + dash + "]}"
		} else {
			payload = dash
		}
	case "/api/v1/dashboard/abc-def-ghi":
		payload = dash
	case "/api/v1/hosts":
		payload = `{"host_list":[{"id":1,"name":"one","host_name":"one","up":true,"tags_by_source":{"test":["env:prod"]}}],"total_matching":1,"total_returned":1}`
	case "/api/v1/hosts/totals":
		payload = `{"total_active":3,"total_up":2}`
	case "/api/v1/tags/hosts/one":
		payload = `{"tags":["env:prod"]}`
	case "/api/v1/events":
		payload = `{"events":[{"id":1,"title":"Deploy api","source_type_name":"deployment","date_happened":1772712000,"tags":["service:api"]}],"event":{"id":1,"title":"Deploy api"}}`
	case "/api/v2/events/search", "/api/v2/audit/events/search":
		payload = `{"data":[{"id":"e","attributes":{"timestamp":"2026-03-05T12:00:00Z","message":"API rollout","tags":["source:deployment","service:api"],"attributes":{"title":"Deploy API","evt":{"name":"Deploy","category":"change"},"monitor":{"id":7,"transition":{"source_state":"OK","destination_state":"Alert"}}}}}]}`
	case "/api/v2/logs/events/search":
		payload = `{"data":[` + logRow + "," + logRow + "]}"
	case "/api/v2/logs/analytics/aggregate":
		payload = `{"data":{"buckets":[{"by":{"service":"api","status":"info"},"computes":{"c0":1000000}}]}}`
		if strings.Contains(string(body), "timeseries") {
			payload = `{"data":{"buckets":[{"computes":{"c0":[{"time":"2026-03-05T12:00:00Z","value":2}]}}]}}`
		}
	case "/api/v2/spans/events/search":
		payload = spans
	case "/api/v2/spans/analytics/aggregate":
		payload = `{"data":[{"attributes":{"by":{"service":"api","env":"prod","operation_name":"http.request","@span.kind":"server","resource_name":"GET /api"},"compute":{"c0":41}}}]}`
	case "/api/v2/incidents":
		if r.Method == "GET" {
			payload = `{"data":[` + incident + "]}"
		} else {
			payload = `{"data":` + incident + "}"
		}
	case "/api/v2/incidents/i7":
		payload = `{"data":` + incident + "}"
	case "/api/v2/downtime":
		if r.Method == "GET" {
			payload = `{"data":[{"id":"d","attributes":{"status":"active","scope":"service:api"}}]}`
		} else {
			payload = `{"data":{"id":"d"}}`
		}
	case "/api/v1/slo":
		payload = `{"data":[` + slo + "]}"
	case "/api/v1/slo/slo1":
		payload = `{"data":` + slo + "}"
	case "/api/v1/search":
		payload = `{"results":{"metrics":["system.cpu.user","trace.http.request"]}}`
	case "/api/v2/metrics/system.cpu.user/all-tags", "/api/v2/metrics/system.cpu.user/volumes":
		payload = `{"data":{"attributes":{"tags":["env:prod","service:api"],"distinct_volume":2}}}`
	case "/api/v1/metrics/system.cpu.user":
		payload = `{"type":"gauge","unit":"percent","description":"CPU"}`
	case "/api/v1/query":
		now := time.Now().UnixMilli()
		var series []string
		for i, val := range []float64{82, 1, .05, .22, .35, 500000000, 4000000} {
			series = append(series, fmt.Sprintf(`{"query_index":%d,"metric":"system.cpu.user","scope":"service:api,resource_name:get_api,host:one,version:v1,peer.service:db","pointlist":[[%d,%g],[%d,%g]],"interval":60}`, i, now-60000, val, now, val))
		}
		payload = `{"status":"ok","series":[` + strings.Join(series, ",") + "]}"
	case "/api/v2/query/timeseries":
		payload = `{"data":{"attributes":{"series":[{"group_tags":["service:api"],"unit":[{"name":"second"}]}],"times":[1,2],"values":[[1,null]]}}}`
	case "/api/v2/query/scalar":
		payload = `{"data":{"attributes":{"columns":[{"name":"service","type":"group","values":[["api"]]},{"name":"total","type":"number","values":[2]}]}}}`
	case "/api/v2/services/definitions":
		payload = `{"data":[` + svc + "]}"
	case "/api/v2/services/definitions/api":
		payload = `{"data":` + svc + "}"
	case "/api/v2/usage/estimated_cost":
		payload = `{"data":[{"attributes":{"date":"2026-03-01","total_cost":230,"charges":[{"product_name":"logs","cost":32}]}}]}`
	case "/api/v1/usage/summary":
		payload = `{"usage":[{"date":"2026-03-01","infra_host_top99p":40}]}`
	case "/api/v1/usage/top_avg_metrics":
		payload = `{"usage":[{"metric_name":"cart.count","avg_metric_hour":1200,"max_metric_hour":9000}]}`
	case "/api/v1/synthetics/tests":
		payload = `{"tests":[{"public_id":"t1","name":"Web","status":"live"}]}`
	case "/api/v1/synthetics/tests/t1":
		payload = `{"public_id":"t1","name":"Web"}`
	case "/api/v1/synthetics/tests/trigger":
		payload = `{"batch_id":"b7","results":[]}`
	case "/api/v2/integration/gcp/accounts":
		payload = `{"data":[{"id":"gcp1","attributes":{"client_email":"demo@example.invalid","automute":true,"host_filters":["env:prod"]}}]}`
	case "/api/v2/integration/gcp/accounts/gcp1":
		payload = `{"data":{"id":"gcp1"}}`
	case "/api/v2/containers":
		payload = `{"data":[{"id":"c1","attributes":{"name":"api","state":"running","host":"one","tags":["env:prod"]}}]}`
	case "/api/v2/error-tracking/issues/search":
		payload = `{"data":[{"id":"e","attributes":{"total_count":3},"relationships":{"issue":{"data":{"id":"e"}}}}],"included":[{"type":"issue","id":"e","attributes":{"error_type":"ExampleError","service":"api"}}]}`
	case "/api/v1/notebooks":
		if r.Method == "GET" {
			payload = `{"data":[{"id":1,"attributes":{"name":"Demo"}}]}`
		} else {
			payload = `{"data":{"id":1,"attributes":{"name":"Demo"}}}`
		}
	case "/api/v2/ci/pipelines/events/search", "/api/v2/security_monitoring/signals/search", "/api/v2/rum/events/search":
		payload = `{"data":[{"id":"p","attributes":{"timestamp":"2026-03-05T12:00:00Z","message":"demo","service":"api","status":"ok"}}]}`
	default:
		if r.Method == "GET" {
			http.Error(w, "unknown fixture "+path, 404)
			return
		}
	}
	_, _ = io.WriteString(w, payload)
}
