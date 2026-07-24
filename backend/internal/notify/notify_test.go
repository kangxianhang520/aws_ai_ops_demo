package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const alarmJSON = `{
	"AlarmName": "aiops-dev-api-5xx",
	"AlarmDescription": "API 5XX 错误超出阈值",
	"NewStateValue": "ALARM",
	"OldStateValue": "OK",
	"NewStateReason": "Threshold Crossed: 5 datapoints were greater than the threshold",
	"StateChangeTime": "2026-07-23T00:00:00.000+0000",
	"Region": "US West (Oregon)",
	"Trigger": {"MetricName": "5XXError", "Namespace": "AWS/ApiGateway"}
}`

func TestParseAlarm(t *testing.T) {
	alarm, err := ParseAlarm(alarmJSON)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if alarm.AlarmName != "aiops-dev-api-5xx" || alarm.Trigger.MetricName != "5XXError" {
		t.Fatalf("unexpected alarm: %+v", alarm)
	}
}

func TestParseAlarmRejectsInvalid(t *testing.T) {
	if _, err := ParseAlarm(`{"foo":1}`); err == nil {
		t.Fatal("expected error for message without AlarmName")
	}
	if _, err := ParseAlarm(`not-json`); err == nil {
		t.Fatal("expected error for invalid json")
	}
}

func TestBuildCardDistinguishesAlarmAndRecovery(t *testing.T) {
	alarm, _ := ParseAlarm(alarmJSON)
	card := BuildCard(alarm)
	if !strings.Contains(card.Title, "🔴") || !strings.Contains(card.Markdown, "出事了") {
		t.Fatalf("expected alarm card, got %+v", card)
	}
	alarm.NewStateValue = "OK"
	recovery := BuildCard(alarm)
	if !strings.Contains(recovery.Title, "🟢") || !strings.Contains(recovery.Markdown, "已恢复") {
		t.Fatalf("expected recovery card, got %+v", recovery)
	}
}

func TestSignIsDeterministic(t *testing.T) {
	first := Sign(1753228800000, "secret-value")
	second := Sign(1753228800000, "secret-value")
	if first == "" || first != second {
		t.Fatalf("expected stable signature, got %q vs %q", first, second)
	}
	if first == Sign(1753228800001, "secret-value") {
		t.Fatal("different timestamps must produce different signatures")
	}
}

func TestSendPostsSignedMarkdown(t *testing.T) {
	var gotQuery string
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		payload, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(payload, &gotBody)
		_, _ = io.WriteString(w, `{"errcode":0,"errmsg":"ok"}`)
	}))
	defer server.Close()

	client := NewClient(server.URL+"/robot/send?access_token=token", "secret-value")
	client.now = func() time.Time { return time.UnixMilli(1753228800000) }
	card := Card{Title: "🔴 test", Markdown: "### body"}
	if err := client.Send(context.Background(), card); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(gotQuery, "timestamp=1753228800000") || !strings.Contains(gotQuery, "sign=") {
		t.Fatalf("expected signed query, got %q", gotQuery)
	}
	markdown, _ := gotBody["markdown"].(map[string]any)
	if gotBody["msgtype"] != "markdown" || markdown["text"] != "### body" {
		t.Fatalf("unexpected payload: %+v", gotBody)
	}
}

func TestSendSurfacesDingTalkError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"errcode":310000,"errmsg":"sign not match"}`)
	}))
	defer server.Close()
	client := NewClient(server.URL, "")
	if err := client.Send(context.Background(), Card{Title: "t", Markdown: "m"}); err == nil {
		t.Fatal("expected error when dingtalk rejects the message")
	}
}

func TestSendUsesActionCardWhenButtonsExist(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = io.WriteString(w, `{"errcode":0,"errmsg":"ok"}`)
	}))
	defer server.Close()
	client := NewClient(server.URL, "")
	err := client.Send(context.Background(), Card{
		Title: "rollback", Markdown: "confirm", Buttons: []Button{{Title: "确认回滚", URL: "https://example.com/confirm"}},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	actionCard, _ := gotBody["actionCard"].(map[string]any)
	buttons, _ := actionCard["btns"].([]any)
	if gotBody["msgtype"] != "actionCard" || len(buttons) != 1 {
		t.Fatalf("unexpected action card payload: %+v", gotBody)
	}
}

func TestUnconfiguredClient(t *testing.T) {
	if NewClient("", "").Configured() {
		t.Fatal("empty webhook must report unconfigured")
	}
	if !NewClient("https://example.com", "").Configured() {
		t.Fatal("webhook without secret is still configured")
	}
}
