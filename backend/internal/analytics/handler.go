package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/aws/aws-lambda-go/events"
)

type Searcher interface {
	Search(context.Context, string, map[string]any) (string, error)
}

type Handler struct {
	search     Searcher
	corsOrigin string
	now        func() time.Time
}

type NamedCount struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type TimelinePoint struct {
	Time       string `json:"time"`
	Count      int64  `json:"count"`
	ErrorCount int64  `json:"errorCount"`
}

type WebVital struct {
	Name    string  `json:"name"`
	Average float64 `json:"average"`
	Count   int64   `json:"count"`
}

type Summary struct {
	GeneratedAt          string          `json:"generatedAt"`
	Hours                int             `json:"hours"`
	TotalEvents          int64           `json:"totalEvents"`
	UniqueSessions       int64           `json:"uniqueSessions"`
	ErrorEvents          int64           `json:"errorEvents"`
	AverageAPIDurationMs float64         `json:"averageApiDurationMs"`
	EventTypes           []NamedCount    `json:"eventTypes"`
	Timeline             []TimelinePoint `json:"timeline"`
	WebVitals            []WebVital      `json:"webVitals"`
}

func NewHandler(search Searcher, corsOrigin string) *Handler {
	if corsOrigin == "" {
		corsOrigin = "*"
	}
	return &Handler{search: search, corsOrigin: corsOrigin, now: time.Now}
}

func (h *Handler) Handle(ctx context.Context, request events.APIGatewayProxyRequest) (events.APIGatewayProxyResponse, error) {
	if request.HTTPMethod == "OPTIONS" {
		return h.response(204, map[string]any{}), nil
	}
	if request.HTTPMethod != "GET" {
		return h.response(405, map[string]any{"message": "方法不允许"}), nil
	}
	hours := 24
	if raw := request.QueryStringParameters["hours"]; raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 168 {
			return h.response(400, map[string]any{"message": "hours 必须是 1 到 168 之间的整数"}), nil
		}
		hours = parsed
	}

	interval := "1h"
	if hours <= 6 {
		interval = "15m"
	} else if hours > 72 {
		interval = "6h"
	}
	query := buildQuery(hours, interval)
	raw, err := h.search.Search(ctx, "telemetry-*", query)
	if err != nil {
		log.Printf("query telemetry analytics: %v", err)
		return h.response(502, map[string]any{"message": "日志统计暂时不可用"}), nil
	}
	summary, err := decodeSummary(raw, hours, h.now().UTC())
	if err != nil {
		log.Printf("decode telemetry analytics: %v", err)
		return h.response(502, map[string]any{"message": "日志统计结果无效"}), nil
	}
	return h.response(200, summary), nil
}

func buildQuery(hours int, interval string) map[string]any {
	errorFilter := map[string]any{"terms": map[string]any{"type.keyword": []string{"frontend_error", "unhandled_rejection", "resource_error", "api_error"}}}
	return map[string]any{
		"size":             0,
		"track_total_hits": true,
		"query":            map[string]any{"range": map[string]any{"occurredAt": map[string]any{"gte": fmt.Sprintf("now-%dh", hours), "lte": "now"}}},
		"aggs": map[string]any{
			"unique_sessions": map[string]any{"cardinality": map[string]any{"field": "sessionId.keyword"}},
			"error_events":    map[string]any{"filter": errorFilter},
			"event_types":     map[string]any{"terms": map[string]any{"field": "type.keyword", "size": 16}},
			"timeline": map[string]any{
				"date_histogram": map[string]any{"field": "occurredAt", "fixed_interval": interval, "min_doc_count": 0, "extended_bounds": map[string]any{"min": fmt.Sprintf("now-%dh", hours), "max": "now"}},
				"aggs":           map[string]any{"errors": map[string]any{"filter": errorFilter}},
			},
			"api_performance": map[string]any{
				"filter": map[string]any{"term": map[string]any{"type.keyword": "api_performance"}},
				"aggs":   map[string]any{"average_duration": map[string]any{"avg": map[string]any{"field": "attributes.durationMs"}}},
			},
			"web_vitals": map[string]any{
				"filter": map[string]any{"term": map[string]any{"type.keyword": "web_vital"}},
				"aggs": map[string]any{"metrics": map[string]any{
					"terms": map[string]any{"field": "attributes.metricName.keyword", "size": 8},
					"aggs":  map[string]any{"average_scaled": map[string]any{"avg": map[string]any{"field": "attributes.metricValueScaled"}}},
				}},
			},
		},
	}
}

type searchResponse struct {
	Hits struct {
		Total struct {
			Value int64 `json:"value"`
		} `json:"total"`
	} `json:"hits"`
	Aggregations struct {
		UniqueSessions struct {
			Value float64 `json:"value"`
		} `json:"unique_sessions"`
		ErrorEvents struct {
			DocCount int64 `json:"doc_count"`
		} `json:"error_events"`
		EventTypes struct {
			Buckets []termBucket `json:"buckets"`
		} `json:"event_types"`
		Timeline struct {
			Buckets []timelineBucket `json:"buckets"`
		} `json:"timeline"`
		APIPerformance struct {
			AverageDuration struct {
				Value *float64 `json:"value"`
			} `json:"average_duration"`
		} `json:"api_performance"`
		WebVitals struct {
			Metrics struct {
				Buckets []vitalBucket `json:"buckets"`
			} `json:"metrics"`
		} `json:"web_vitals"`
	} `json:"aggregations"`
}

type termBucket struct {
	Key      string `json:"key"`
	DocCount int64  `json:"doc_count"`
}

type timelineBucket struct {
	KeyAsString string `json:"key_as_string"`
	DocCount    int64  `json:"doc_count"`
	Errors      struct {
		DocCount int64 `json:"doc_count"`
	} `json:"errors"`
}

type vitalBucket struct {
	Key           string `json:"key"`
	DocCount      int64  `json:"doc_count"`
	AverageScaled struct {
		Value *float64 `json:"value"`
	} `json:"average_scaled"`
}

func decodeSummary(raw string, hours int, now time.Time) (Summary, error) {
	var result searchResponse
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return Summary{}, err
	}
	summary := Summary{
		GeneratedAt: now.Format(time.RFC3339), Hours: hours, TotalEvents: result.Hits.Total.Value,
		UniqueSessions: int64(result.Aggregations.UniqueSessions.Value), ErrorEvents: result.Aggregations.ErrorEvents.DocCount,
		EventTypes: []NamedCount{}, Timeline: []TimelinePoint{}, WebVitals: []WebVital{},
	}
	if result.Aggregations.APIPerformance.AverageDuration.Value != nil {
		summary.AverageAPIDurationMs = *result.Aggregations.APIPerformance.AverageDuration.Value
	}
	for _, bucket := range result.Aggregations.EventTypes.Buckets {
		summary.EventTypes = append(summary.EventTypes, NamedCount{Name: bucket.Key, Count: bucket.DocCount})
	}
	for _, bucket := range result.Aggregations.Timeline.Buckets {
		summary.Timeline = append(summary.Timeline, TimelinePoint{Time: bucket.KeyAsString, Count: bucket.DocCount, ErrorCount: bucket.Errors.DocCount})
	}
	for _, bucket := range result.Aggregations.WebVitals.Metrics.Buckets {
		average := 0.0
		if bucket.AverageScaled.Value != nil {
			divisor := 1_000.0
			if bucket.Key == "CLS" {
				divisor = 1_000_000.0
			}
			average = *bucket.AverageScaled.Value / divisor
		}
		summary.WebVitals = append(summary.WebVitals, WebVital{Name: bucket.Key, Average: average, Count: bucket.DocCount})
	}
	return summary, nil
}

func (h *Handler) response(status int, body any) events.APIGatewayProxyResponse {
	payload, _ := json.Marshal(body)
	return events.APIGatewayProxyResponse{StatusCode: status, Headers: map[string]string{
		"access-control-allow-origin": h.corsOrigin, "access-control-allow-methods": "GET,OPTIONS",
		"access-control-allow-headers": "content-type", "content-type": "application/json; charset=utf-8", "cache-control": "public, max-age=30",
	}, Body: string(payload)}
}
