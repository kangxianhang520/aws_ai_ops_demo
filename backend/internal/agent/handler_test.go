package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/notify"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/rollback"
)

const alarmBody = `{"AlarmName":"aiops-dev-api-5xx","AlarmDescription":"API 5XX","NewStateValue":"ALARM","NewStateReason":"threshold crossed","StateChangeTime":"2026-07-23T01:00:00.000+0000","Region":"US West","Trigger":{"MetricName":"5XXError","Namespace":"AWS/ApiGateway"}}`
const okBody = `{"AlarmName":"aiops-dev-api-5xx","NewStateValue":"OK","NewStateReason":"back to normal","StateChangeTime":"2026-07-23T02:00:00.000+0000"}`

type fakeEngine struct {
	analysis string
	err      error
	calls    int
}

func (f *fakeEngine) Investigate(_ context.Context, _, _ string) (string, error) {
	f.calls++
	return f.analysis, f.err
}

type fakeMessenger struct {
	cards []notify.Card
}

func (f *fakeMessenger) Configured() bool { return true }
func (f *fakeMessenger) Send(_ context.Context, card notify.Card) error {
	f.cards = append(f.cards, card)
	return nil
}

type fakeIssues struct {
	created   []string
	closed    []int
	issue     Issue
	createErr error
	closeErr  error
}

func (f *fakeIssues) Configured() bool { return true }
func (f *fakeIssues) CreateIssue(_ context.Context, title, _ string, _ []string) (Issue, error) {
	f.created = append(f.created, title)
	return f.issue, f.createErr
}
func (f *fakeIssues) CloseIssue(_ context.Context, number int, _ string) error {
	f.closed = append(f.closed, number)
	return f.closeErr
}

type fakeStatus struct {
	alarmState string
	trend      []float64
}

type fakeRollbackPlanner struct {
	proposal rollback.Proposal
	calls    int
}

func (f *fakeRollbackPlanner) Propose(_ context.Context, _ string, _ int) (rollback.Proposal, error) {
	f.calls++
	return f.proposal, nil
}

func (f *fakeStatus) AlarmState(_ context.Context, _ string) (string, error) {
	return f.alarmState, nil
}
func (f *fakeStatus) ErrorTrend(_ context.Context) ([]float64, error) { return f.trend, nil }

type fakeState struct {
	claimed   map[string]bool
	incidents map[string]Incident
}

func newFakeState() *fakeState {
	return &fakeState{claimed: map[string]bool{}, incidents: map[string]Incident{}}
}

func (f *fakeState) Claim(_ context.Context, key string, _ time.Duration) (bool, error) {
	if f.claimed[key] {
		return false, nil
	}
	f.claimed[key] = true
	return true, nil
}
func (f *fakeState) Release(_ context.Context, key string) error {
	delete(f.claimed, key)
	return nil
}
func (f *fakeState) OpenIncident(_ context.Context, incident Incident) error {
	f.incidents[incident.AlarmName] = incident
	return nil
}
func (f *fakeState) GetIncident(_ context.Context, alarmName string) (*Incident, error) {
	if incident, ok := f.incidents[alarmName]; ok {
		return &incident, nil
	}
	return nil, nil
}
func (f *fakeState) CloseIncident(_ context.Context, alarmName string) error {
	delete(f.incidents, alarmName)
	return nil
}
func (f *fakeState) MarkEscalated(_ context.Context, alarmName string) error {
	incident := f.incidents[alarmName]
	incident.Escalated = true
	f.incidents[alarmName] = incident
	return nil
}
func (f *fakeState) ListOpenIncidents(_ context.Context) ([]Incident, error) {
	items := make([]Incident, 0, len(f.incidents))
	for _, incident := range f.incidents {
		items = append(items, incident)
	}
	return items, nil
}

func newTestHandler() (*Handler, *fakeEngine, *fakeMessenger, *fakeIssues, *fakeStatus, *fakeState) {
	engine := &fakeEngine{analysis: "**根因** 新发版导致"}
	messenger := &fakeMessenger{}
	issues := &fakeIssues{issue: Issue{Number: 7, URL: "https://github.com/o/r/issues/7"}}
	status := &fakeStatus{alarmState: "OK"}
	state := newFakeState()
	return NewHandler(engine, messenger, issues, status, state, "dev"), engine, messenger, issues, status, state
}

func sqsEvent(body string) events.SQSEvent {
	return events.SQSEvent{Records: []events.SQSMessage{{MessageId: "m1", Body: body}}}
}

func TestAlarmOpensIncidentIssueAndCard(t *testing.T) {
	handler, engine, messenger, issues, _, state := newTestHandler()
	if err := handler.HandleSQS(context.Background(), sqsEvent(alarmBody)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if engine.calls != 1 || len(issues.created) != 1 {
		t.Fatalf("expected 1 investigation and 1 issue, got %d/%d", engine.calls, len(issues.created))
	}
	incident := state.incidents["aiops-dev-api-5xx"]
	if incident.IssueNumber != 7 {
		t.Fatalf("expected issue #7 stored, got %+v", incident)
	}
	if len(messenger.cards) != 1 || !strings.Contains(messenger.cards[0].Markdown, "根因") {
		t.Fatalf("expected analysis card, got %+v", messenger.cards)
	}
	card := messenger.cards[0]
	if !strings.Contains(card.Markdown, "工单：GitHub Issue #7") {
		t.Fatalf("expected visible issue number in card body, got %q", card.Markdown)
	}
	if len(card.Buttons) != 1 || card.Buttons[0].Title != "查看 GitHub 工单 #7" || card.Buttons[0].URL != issues.issue.URL {
		t.Fatalf("expected issue link button, got %+v", card.Buttons)
	}
}

func TestDuplicateMessageIsIdempotent(t *testing.T) {
	handler, engine, _, issues, _, _ := newTestHandler()
	_ = handler.HandleSQS(context.Background(), sqsEvent(alarmBody))
	if err := handler.HandleSQS(context.Background(), sqsEvent(alarmBody)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if engine.calls != 1 || len(issues.created) != 1 {
		t.Fatalf("duplicate must be skipped, got %d investigations %d issues", engine.calls, len(issues.created))
	}
}

func TestOpenIncidentSuppressesNewIssue(t *testing.T) {
	handler, engine, _, issues, _, state := newTestHandler()
	state.incidents["aiops-dev-api-5xx"] = Incident{AlarmName: "aiops-dev-api-5xx", IssueNumber: 3}
	if err := handler.HandleSQS(context.Background(), sqsEvent(alarmBody)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if engine.calls != 0 || len(issues.created) != 0 {
		t.Fatal("existing incident must not trigger a second investigation or issue")
	}
}

func TestRecoveryClosesIssueAfterRecheck(t *testing.T) {
	handler, _, messenger, issues, _, state := newTestHandler()
	state.incidents["aiops-dev-api-5xx"] = Incident{AlarmName: "aiops-dev-api-5xx", IssueNumber: 7}
	if err := handler.HandleSQS(context.Background(), sqsEvent(okBody)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(issues.closed) != 1 || issues.closed[0] != 7 {
		t.Fatalf("expected issue #7 closed, got %v", issues.closed)
	}
	if _, open := state.incidents["aiops-dev-api-5xx"]; open {
		t.Fatal("incident must be removed after recovery")
	}
	if len(messenger.cards) != 1 || !strings.Contains(messenger.cards[0].Title, "销案") {
		t.Fatalf("expected resolution card, got %+v", messenger.cards)
	}
}

func TestRecheckKeepsIncidentWhenStillAlarming(t *testing.T) {
	handler, _, _, issues, status, state := newTestHandler()
	status.alarmState = "ALARM"
	state.incidents["aiops-dev-api-5xx"] = Incident{AlarmName: "aiops-dev-api-5xx", IssueNumber: 7}
	if err := handler.HandleSQS(context.Background(), sqsEvent(okBody)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(issues.closed) != 0 {
		t.Fatal("issue must stay open when recheck still shows ALARM")
	}
}

func TestPatrolEscalatesStaleIncident(t *testing.T) {
	handler, _, messenger, _, _, state := newTestHandler()
	state.incidents["aiops-dev-api-5xx"] = Incident{
		AlarmName: "aiops-dev-api-5xx", IssueNumber: 7, OpenedAt: time.Now().Add(-time.Hour),
	}
	if err := handler.HandlePatrol(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(messenger.cards) != 1 || !messenger.cards[0].AtAll {
		t.Fatalf("expected @all escalation card, got %+v", messenger.cards)
	}
	if !state.incidents["aiops-dev-api-5xx"].Escalated {
		t.Fatal("incident must be marked escalated")
	}
	// 再巡一轮不应重复升级。
	if err := handler.HandlePatrol(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(messenger.cards) != 1 {
		t.Fatal("escalation must fire only once")
	}
}

func TestPatrolWakesModelOnlyWhenClimbing(t *testing.T) {
	handler, engine, messenger, _, status, _ := newTestHandler()
	status.trend = []float64{0, 0, 0}
	if err := handler.HandlePatrol(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if engine.calls != 0 {
		t.Fatal("flat trend must not wake the model")
	}
	status.trend = []float64{1, 3, 8}
	if err := handler.HandlePatrol(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if engine.calls != 1 || len(messenger.cards) != 1 || !strings.Contains(messenger.cards[0].Title, "巡检") {
		t.Fatalf("climbing trend must produce a patrol warning, cards=%+v", messenger.cards)
	}
}

func TestEngineErrorBubblesUpAndReleasesClaim(t *testing.T) {
	handler, engine, _, issues, _, state := newTestHandler()
	engine.err = errors.New("bedrock unavailable")
	if err := handler.HandleSQS(context.Background(), sqsEvent(alarmBody)); err == nil {
		t.Fatal("engine failure must return error so SQS retries and eventually dead-letters")
	}
	if len(state.claimed) != 0 {
		t.Fatal("claim must be released on failure so the retry can reprocess")
	}
	// 恢复后重试应能完整处理。
	engine.err = nil
	if err := handler.HandleSQS(context.Background(), sqsEvent(alarmBody)); err != nil {
		t.Fatalf("retry should succeed, got %v", err)
	}
	if len(issues.created) != 1 {
		t.Fatal("retry must complete the investigation")
	}
}

func TestIssueCreateFailureRetriesWithoutLeavingLocks(t *testing.T) {
	handler, _, _, issues, _, state := newTestHandler()
	issues.createErr = errors.New("github unavailable")
	if err := handler.HandleSQS(context.Background(), sqsEvent(alarmBody)); err == nil {
		t.Fatal("GitHub create failure must be retried by SQS")
	}
	if len(state.claimed) != 0 {
		t.Fatalf("event and incident claims must be released, got %v", state.claimed)
	}
	if len(state.incidents) != 0 {
		t.Fatal("failed issue creation must not leave a half-open incident")
	}
}

func TestRecommendedRollbackAddsOneTimeConfirmationButton(t *testing.T) {
	handler, engine, messenger, _, _, _ := newTestHandler()
	engine.analysis = "**根因** 新发版异常\n\n**证据** 部署后错误上涨\n\n**建议** 回滚\n\n**回滚判断**：建议"
	planner := &fakeRollbackPlanner{proposal: rollback.Proposal{
		ConfirmationURL: "https://example.com/ops/rollback?sig=signed", TargetSHA: "0123456789abcdef0123456789abcdef01234567",
		ExpiresAt: time.Date(2026, 7, 23, 2, 15, 0, 0, time.UTC),
	}}
	handler.rollback = planner
	if err := handler.HandleSQS(context.Background(), sqsEvent(alarmBody)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if planner.calls != 1 || len(messenger.cards) != 1 || len(messenger.cards[0].Buttons) != 2 {
		t.Fatalf("expected issue and rollback buttons, calls=%d cards=%+v", planner.calls, messenger.cards)
	}
	if messenger.cards[0].Buttons[0].Title != "查看 GitHub 工单 #7" || messenger.cards[0].Buttons[1].Title != "人工确认回滚" {
		t.Fatalf("unexpected action buttons: %+v", messenger.cards[0].Buttons)
	}
}

func TestShouldProposeRollbackMarkdownVariants(t *testing.T) {
	tests := []struct {
		name     string
		analysis string
		want     bool
	}{
		{name: "bold same line", analysis: "**回滚判断**：建议", want: true},
		{name: "markdown heading next line", analysis: "## 回滚判断\n\n建议", want: true},
		{name: "ascii colon", analysis: "回滚判断: 建议", want: true},
		{name: "not recommended", analysis: "## 回滚判断\n\n不建议", want: false},
		{name: "suggestion elsewhere", analysis: "**建议**：回滚\n\n## 回滚判断\n\n不建议", want: false},
		{name: "missing decision section", analysis: "建议检查最近部署", want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := shouldProposeRollback(test.analysis); got != test.want {
				t.Fatalf("shouldProposeRollback(%q) = %v, want %v", test.analysis, got, test.want)
			}
		})
	}
}
