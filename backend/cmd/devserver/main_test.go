package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLocalOpsStatusProvidesPopulatedAndEmptyScenarios(t *testing.T) {
	populated := httptest.NewRecorder()
	localOpsStatusHandler(populated, httptest.NewRequest(http.MethodGet, "/ops/status", nil))
	if populated.Code != http.StatusOK {
		t.Fatalf("populated status = %d", populated.Code)
	}
	var snapshot struct {
		Alarms    []any `json:"alarms"`
		Incidents []any `json:"incidents"`
		Deployment struct {
			CurrentSHA string `json:"currentSha"`
		} `json:"deployment"`
	}
	if err := json.Unmarshal(populated.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Alarms) < 3 || len(snapshot.Incidents) < 2 || len(snapshot.Deployment.CurrentSHA) != 40 {
		t.Fatalf("incomplete local operations fixture: %#v", snapshot)
	}

	empty := httptest.NewRecorder()
	localOpsStatusHandler(empty, httptest.NewRequest(http.MethodGet, "/ops/status?scenario=empty", nil))
	if err := json.Unmarshal(empty.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Alarms) != 0 || len(snapshot.Incidents) != 0 {
		t.Fatalf("empty scenario returned data: %#v", snapshot)
	}
}

func TestLocalAnalyticsFixtureContainsCharts(t *testing.T) {
	response := httptest.NewRecorder()
	localAnalyticsHandler(response, httptest.NewRequest(http.MethodGet, "/analytics", nil))
	var summary struct {
		TotalEvents int   `json:"totalEvents"`
		Timeline    []any `json:"timeline"`
		WebVitals   []any `json:"webVitals"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	if summary.TotalEvents == 0 || len(summary.Timeline) < 12 || len(summary.WebVitals) < 4 {
		t.Fatalf("incomplete local analytics fixture: %#v", summary)
	}
}
