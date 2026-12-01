package datadog

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
)

// EstimatedCostCharge is one product line item inside an org's monthly
// estimated cost response (/api/v2/usage/estimated_cost).
type EstimatedCostCharge struct {
	ChargeType  string  `json:"charge_type"`
	ProductName string  `json:"product_name"`
	Cost        float64 `json:"cost"`
}

// EstimatedCostMonth is one monthly cost snapshot from Datadog billing.
type EstimatedCostMonth struct {
	Date      string                `json:"date"`
	OrgName   string                `json:"org_name"`
	TotalCost float64               `json:"total_cost"`
	Charges   []EstimatedCostCharge `json:"charges"`
}

// TopAvgMetric is one custom metric ranked by hourly active time series
// (/api/v1/usage/top_avg_metrics).
type TopAvgMetric struct {
	MetricName     string `json:"metric_name"`
	MetricCategory string `json:"metric_category"`
	AvgMetricHour  int64  `json:"avg_metric_hour"`
	MaxMetricHour  int64  `json:"max_metric_hour"`
}

// GetEstimatedCost returns monthly estimated USD costs from Datadog's v2
// usage API. Requires the usage_read / billing scope on the application key.
func (c *Client) GetEstimatedCost(startMonth, endMonth string) ([]EstimatedCostMonth, error) {
	params := url.Values{}
	params.Set("start_month", startMonth)
	if endMonth != "" {
		params.Set("end_month", endMonth)
	}
	params.Set("view", "summary")

	data, err := c.do("GET", "/api/v2/usage/estimated_cost?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Data []struct {
			Attributes EstimatedCostMonth `json:"attributes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("parse estimated cost: %w", err)
	}
	out := make([]EstimatedCostMonth, 0, len(resp.Data))
	for _, d := range resp.Data {
		out = append(out, d.Attributes)
	}
	return out, nil
}

// GetTopAvgMetrics returns the top custom metrics by average hourly active
// time series for the given month (YYYY-MM).
func (c *Client) GetTopAvgMetrics(month string, limit int) ([]TopAvgMetric, error) {
	if limit <= 0 {
		limit = 25
	}
	params := url.Values{}
	params.Set("month", month)
	params.Set("limit", strconv.Itoa(limit))

	data, err := c.do("GET", "/api/v1/usage/top_avg_metrics?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Usage []TopAvgMetric `json:"usage"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("parse top_avg_metrics: %w", err)
	}
	return resp.Usage, nil
}
