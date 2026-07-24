package searchconfig

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/yingcai/aws-ai-ops-demo/backend/internal/searchstore"
)

const (
	policyID     = "telemetry-retention"
	templateID   = "telemetry-v1"
	indexPrefix  = "telemetry-*"
	retentionDay = 7
)

type Store interface {
	GetJSON(context.Context, string) ([]byte, error)
	PutJSON(context.Context, string, any) ([]byte, error)
	PostJSON(context.Context, string, any) ([]byte, error)
}

type Configurator struct {
	store Store
}

func New(store Store) *Configurator {
	return &Configurator{store: store}
}

// Ensure installs the explicit telemetry template and its seven-day delete policy.
func (c *Configurator) Ensure(ctx context.Context) error {
	if err := c.ensurePolicy(ctx); err != nil {
		return err
	}
	if _, err := c.store.PutJSON(ctx, "/_index_template/"+templateID, indexTemplate()); err != nil {
		return fmt.Errorf("install telemetry index template: %w", err)
	}
	if _, err := c.store.PutJSON(ctx, "/"+indexPrefix+"/_settings", map[string]any{
		"index": map[string]any{"number_of_replicas": 0},
	}); err != nil && !searchstore.IsHTTPStatus(err, 404) {
		return fmt.Errorf("update existing telemetry replicas: %w", err)
	}
	if _, err := c.store.PostJSON(ctx, "/_plugins/_ism/add/"+indexPrefix, map[string]any{
		"policy_id": policyID,
	}); err != nil && !searchstore.IsHTTPStatus(err, 404) {
		return fmt.Errorf("attach telemetry retention policy: %w", err)
	}
	return nil
}

func (c *Configurator) ensurePolicy(ctx context.Context) error {
	path := "/_plugins/_ism/policies/" + policyID
	existing, err := c.store.GetJSON(ctx, path)
	if err != nil {
		if !searchstore.IsHTTPStatus(err, 404) {
			return fmt.Errorf("read telemetry retention policy: %w", err)
		}
	} else {
		var version struct {
			Sequence    int64 `json:"_seq_no"`
			PrimaryTerm int64 `json:"_primary_term"`
		}
		if err := json.Unmarshal(existing, &version); err != nil {
			return fmt.Errorf("decode telemetry retention policy version: %w", err)
		}
		query := url.Values{}
		query.Set("if_seq_no", fmt.Sprint(version.Sequence))
		query.Set("if_primary_term", fmt.Sprint(version.PrimaryTerm))
		path += "?" + query.Encode()
	}
	if _, err := c.store.PutJSON(ctx, path, retentionPolicy()); err != nil {
		return fmt.Errorf("install telemetry retention policy: %w", err)
	}
	return nil
}

func retentionPolicy() map[string]any {
	return map[string]any{"policy": map[string]any{
		"description":   "Delete searchable telemetry indexes after 7 days",
		"default_state": "hot",
		"states": []any{
			map[string]any{
				"name": "hot", "actions": []any{},
				"transitions": []any{map[string]any{
					"state_name": "delete",
					"conditions": map[string]any{"min_index_age": fmt.Sprintf("%dd", retentionDay)},
				}},
			},
			map[string]any{
				"name": "delete", "actions": []any{map[string]any{"delete": map[string]any{}}}, "transitions": []any{},
			},
		},
		"ism_template": map[string]any{"index_patterns": []string{indexPrefix}, "priority": 100},
	}}
}

func indexTemplate() map[string]any {
	textWithKeyword := func(ignoreAbove int) map[string]any {
		return map[string]any{"type": "text", "fields": map[string]any{"keyword": map[string]any{"type": "keyword", "ignore_above": ignoreAbove}}}
	}
	return map[string]any{
		"index_patterns": []string{indexPrefix},
		"priority":       100,
		"version":        1,
		"_meta":          map[string]any{"description": "AWS AI Ops telemetry schema", "managed_by": "CloudFormation"},
		"template": map[string]any{
			"settings": map[string]any{"number_of_shards": 1, "number_of_replicas": 0, "refresh_interval": "10s"},
			"mappings": map[string]any{
				"dynamic": false,
				"properties": map[string]any{
					"requestId":    map[string]any{"type": "keyword", "ignore_above": 128},
					"sessionId":    textWithKeyword(128),
					"type":         textWithKeyword(128),
					"occurredAt":   map[string]any{"type": "date", "format": "strict_date_optional_time_nanos||epoch_millis"},
					"page":         map[string]any{"type": "keyword", "ignore_above": 512},
					"ingestedAt":   map[string]any{"type": "date", "format": "strict_date_optional_time_nanos||epoch_millis"},
					"sourceBucket": map[string]any{"type": "keyword", "ignore_above": 256},
					"sourceKey":    map[string]any{"type": "keyword", "ignore_above": 1024},
					"attributes": map[string]any{"dynamic": false, "properties": map[string]any{
						"message":           textWithKeyword(1024),
						"reason":            textWithKeyword(1024),
						"file":              map[string]any{"type": "keyword", "ignore_above": 1024},
						"url":               map[string]any{"type": "keyword", "ignore_above": 1024},
						"tag":               map[string]any{"type": "keyword", "ignore_above": 64},
						"endpoint":          map[string]any{"type": "keyword", "ignore_above": 512},
						"method":            map[string]any{"type": "keyword", "ignore_above": 16},
						"rating":            map[string]any{"type": "keyword", "ignore_above": 32},
						"mode":              map[string]any{"type": "keyword", "ignore_above": 32},
						"line":              map[string]any{"type": "integer"},
						"score":             map[string]any{"type": "long"},
						"combo":             map[string]any{"type": "integer"},
						"health":            map[string]any{"type": "integer"},
						"renderer":          map[string]any{"type": "integer"},
						"survivedSeconds":   map[string]any{"type": "long"},
						"count":             map[string]any{"type": "long"},
						"dnsMs":             map[string]any{"type": "long"},
						"connectMs":         map[string]any{"type": "long"},
						"ttfbMs":            map[string]any{"type": "long"},
						"domInteractiveMs":  map[string]any{"type": "long"},
						"loadMs":            map[string]any{"type": "long"},
						"transferBytes":     map[string]any{"type": "long"},
						"metricName":        textWithKeyword(64),
						"metricValueScaled": map[string]any{"type": "long"},
						"durationMs":        map[string]any{"type": "long"},
						"status":            map[string]any{"type": "integer"},
						"success":           map[string]any{"type": "boolean"},
						"updated":           map[string]any{"type": "boolean"},
					}},
				},
			},
		},
	}
}
