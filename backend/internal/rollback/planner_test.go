package rollback

import (
	"context"
	"net/url"
	"strconv"
	"testing"
	"time"
)

type fakeParameters map[string]string

func (f fakeParameters) Get(_ context.Context, name string) (string, error) { return f[name], nil }

type captureRequestStore struct{ request Request }

func (s *captureRequestStore) Create(_ context.Context, request Request) error {
	s.request = request
	return nil
}

func TestPlannerCreatesSignedExpiringProposal(t *testing.T) {
	store := &captureRequestStore{}
	planner := NewPlanner(store, fakeParameters{
		"/previous": "0123456789abcdef0123456789abcdef01234567",
		"/secret":   "rollback-secret",
	}, PlannerConfig{
		Environment: "dev", ConfirmationBaseURL: "https://example.com/dev/ops/rollback",
		PreviousSHAParameter: "/previous", SigningSecretParameter: "/secret", TTL: 15 * time.Minute,
	})
	planner.now = func() time.Time { return time.Unix(1_800_000_000, 0) }
	proposal, err := planner.Propose(context.Background(), "api-5xx", 7)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if store.request.TargetSHA != proposal.TargetSHA || store.request.Status != "" || store.request.IssueNumber != 7 {
		t.Fatalf("unexpected request: %+v", store.request)
	}
	parsed, _ := url.Parse(proposal.ConfirmationURL)
	expires, _ := strconv.ParseInt(parsed.Query().Get("expires"), 10, 64)
	if !Verify(parsed.Query().Get("id"), expires, parsed.Query().Get("sig"), "rollback-secret", planner.now()) {
		t.Fatal("proposal signature must verify")
	}
}

func TestVerifyRejectsExpiredAndTamperedLinks(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	expires := now.Add(time.Minute).Unix()
	signature := Sign("request-1", expires, "secret")
	if Verify("request-2", expires, signature, "secret", now) {
		t.Fatal("tampered ID must fail")
	}
	if Verify("request-1", expires, signature, "secret", now.Add(2*time.Minute)) {
		t.Fatal("expired link must fail")
	}
}
