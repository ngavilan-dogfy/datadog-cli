package datadog

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// --- Error Tracking (v2) ---

type ErrorTrackingIssue struct {
	ID         string `json:"id"`
	ErrorType  string `json:"error_type"`
	Message    string `json:"message"`
	Service    string `json:"service"`
	Status     string `json:"status"`
	Count      int64  `json:"count"`
	FirstSeen  int64  `json:"first_seen"`
	LastSeen   int64  `json:"last_seen"`
	Function   string `json:"function,omitempty"`
	FilePath   string `json:"file_path,omitempty"`
	Platform   string `json:"platform,omitempty"`
}

// SearchErrorTrackingIssues queries Datadog's Error Tracking issues endpoint
// (/api/v2/error-tracking/issues/search) for grouped exceptions.
func (c *Client) SearchErrorTrackingIssues(query string, fromMs, toMs int64, limit int) ([]ErrorTrackingIssue, error) {
	if query == "" {
		query = "*"
	}
	if limit <= 0 {
		limit = 25
	}
	body := map[string]any{
		"data": map[string]any{
			"type": "search_request",
			"attributes": map[string]any{
				"query":    query,
				"from":     fromMs,
				"to":       toMs,
				"track":    "trace",
				"order_by": "TOTAL_COUNT",
			},
		},
	}
	data, err := c.do("POST", "/api/v2/error-tracking/issues/search?include=issue", body)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Data []struct {
			ID         string `json:"id"`
			Attributes struct {
				TotalCount int64 `json:"total_count"`
			} `json:"attributes"`
			Relationships struct {
				Issue struct {
					Data struct {
						ID string `json:"id"`
					} `json:"data"`
				} `json:"issue"`
			} `json:"relationships"`
		} `json:"data"`
		Included []struct {
			ID         string `json:"id"`
			Type       string `json:"type"`
			Attributes struct {
				ErrorType string `json:"error_type"`
				ErrorMsg  string `json:"error_message"`
				Service   string `json:"service"`
				State     string `json:"state"`
				FirstSeen int64  `json:"first_seen"`
				LastSeen  int64  `json:"last_seen"`
				Platform  string `json:"platform"`
				Function  string `json:"function_name"`
				FilePath  string `json:"file_path"`
			} `json:"attributes"`
		} `json:"included"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("parse error tracking response: %w", err)
	}

	byID := map[string]ErrorTrackingIssue{}
	for _, inc := range resp.Included {
		if inc.Type != "issue" {
			continue
		}
		a := inc.Attributes
		byID[inc.ID] = ErrorTrackingIssue{
			ID:        inc.ID,
			ErrorType: a.ErrorType,
			Message:   a.ErrorMsg,
			Service:   a.Service,
			Status:    a.State,
			FirstSeen: a.FirstSeen,
			LastSeen:  a.LastSeen,
			Function:  a.Function,
			FilePath:  a.FilePath,
			Platform:  a.Platform,
		}
	}

	var out []ErrorTrackingIssue
	for _, row := range resp.Data {
		id := row.Relationships.Issue.Data.ID
		if id == "" {
			id = row.ID
		}
		item, ok := byID[id]
		if !ok {
			item = ErrorTrackingIssue{ID: id}
		}
		item.Count = row.Attributes.TotalCount
		out = append(out, item)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// --- Containers (v2) ---

type ContainerData struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	ImageName string   `json:"image_name"`
	ImageTag  string   `json:"image_tag"`
	State     string   `json:"state"`
	Host      string   `json:"host"`
	StartedAt string   `json:"started_at"`
	Tags      []string `json:"tags,omitempty"`
}

// ListContainers returns running/tracked containers from /api/v2/containers.
func (c *Client) ListContainers(filter string, limit int) ([]ContainerData, error) {
	if limit <= 0 {
		limit = 50
	}
	params := url.Values{}
	params.Set("page[size]", strconv.Itoa(limit))
	if filter != "" {
		params.Set("filter[tags]", filter)
	}

	data, err := c.do("GET", "/api/v2/containers?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Data []struct {
			ID         string `json:"id"`
			Attributes struct {
				Name      string   `json:"name"`
				ImageName string   `json:"image_name"`
				ImageTag  string   `json:"image_tag"`
				State     string   `json:"state"`
				Host      string   `json:"host"`
				StartedAt string   `json:"started_at"`
				Tags      []string `json:"tags"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("parse containers: %w", err)
	}

	out := make([]ContainerData, 0, len(resp.Data))
	for _, d := range resp.Data {
		a := d.Attributes
		out = append(out, ContainerData{
			ID:        d.ID,
			Name:      a.Name,
			ImageName: a.ImageName,
			ImageTag:  a.ImageTag,
			State:     a.State,
			Host:      a.Host,
			StartedAt: a.StartedAt,
			Tags:      a.Tags,
		})
	}
	return out, nil
}

// --- Notebooks Create (v1) ---

type CreatedNotebook struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

// CreateNotebook creates a Datadog Notebook containing a markdown cell (split
// cleanly on top-level headings if large) and returns its ID and URL.
func (c *Client) CreateNotebook(name, markdown string) (*CreatedNotebook, error) {
	cells := markdownToNotebookCells(markdown)
	body := map[string]any{
		"data": map[string]any{
			"type": "notebooks",
			"attributes": map[string]any{
				"name":   name,
				"status": "published",
				"time":   map[string]string{"live_span": "1h"},
				"cells":  cells,
			},
		},
	}
	data, err := c.do("POST", "/api/v1/notebooks", body)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data struct {
			ID         int64 `json:"id"`
			Attributes struct {
				Name string `json:"name"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("parse notebook response: %w", err)
	}
	return &CreatedNotebook{
		ID:   resp.Data.ID,
		Name: resp.Data.Attributes.Name,
		URL:  c.BrowseURL(fmt.Sprintf("/notebook/%d", resp.Data.ID)),
	}, nil
}

func markdownToNotebookCells(md string) []map[string]any {
	md = strings.TrimSpace(md)
	if md == "" {
		md = "_Empty notebook_"
	}
	// Split on "## " section headings so long reports become clean cells.
	lines := strings.Split(md, "\n")
	var sections []string
	var cur []string
	for _, l := range lines {
		if strings.HasPrefix(l, "## ") && len(cur) > 0 {
			sections = append(sections, strings.TrimSpace(strings.Join(cur, "\n")))
			cur = nil
		}
		cur = append(cur, l)
	}
	if len(cur) > 0 {
		sections = append(sections, strings.TrimSpace(strings.Join(cur, "\n")))
	}
	cells := make([]map[string]any, 0, len(sections))
	for _, s := range sections {
		if s == "" {
			continue
		}
		cells = append(cells, map[string]any{
			"type": "notebook_cells",
			"attributes": map[string]any{
				"definition": map[string]any{
					"type": "markdown",
					"text": s,
				},
			},
		})
	}
	return cells
}
