package leaderboard

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
)

type fakeStore struct {
	updated bool
	items   []Score
	err     error
	put     Score
}

func (f *fakeStore) PutHigherScore(_ context.Context, score Score) (bool, error) {
	f.put = score
	return f.updated, f.err
}

func (f *fakeStore) TopScores(_ context.Context, _ int32) ([]Score, error) {
	return f.items, f.err
}

func TestSubmitScore(t *testing.T) {
	store := &fakeStore{updated: true}
	handler := NewHandler(store, "*")
	handler.now = func() time.Time { return time.Date(2026, 7, 22, 0, 0, 0, 0, time.UTC) }
	response, err := handler.Handle(context.Background(), events.APIGatewayProxyRequest{
		HTTPMethod: "POST", Resource: "/score",
		Body: `{"requestId":"req-1","playerName":"cloud-player","score":42}`,
	})
	if err != nil || response.StatusCode != 200 {
		t.Fatalf("expected 200, got %d, err=%v", response.StatusCode, err)
	}
	if store.put.Score != 42 || store.put.PlayerName != "cloud-player" {
		t.Fatalf("unexpected stored score: %+v", store.put)
	}
}

func TestRejectsInvalidScore(t *testing.T) {
	handler := NewHandler(&fakeStore{}, "*")
	response, err := handler.Handle(context.Background(), events.APIGatewayProxyRequest{
		HTTPMethod: "POST", Resource: "/score",
		Body: `{"requestId":"req-1","playerName":"player","score":-1}`,
	})
	if err != nil || response.StatusCode != 400 {
		t.Fatalf("expected 400, got %d, err=%v", response.StatusCode, err)
	}
}

func TestLeaderboard(t *testing.T) {
	store := &fakeStore{items: []Score{{PlayerName: "player", Score: 42, UpdatedAt: "2026-07-22T00:00:00Z"}}}
	handler := NewHandler(store, "*", "17")
	response, err := handler.Handle(context.Background(), events.APIGatewayProxyRequest{
		HTTPMethod: "GET", Resource: "/leaderboard", QueryStringParameters: map[string]string{"limit": "5"},
	})
	if err != nil || response.StatusCode != 200 {
		t.Fatalf("expected 200, got %d, err=%v", response.StatusCode, err)
	}
	var payload struct {
		Items []Score `json:"items"`
	}
	if err := json.Unmarshal([]byte(response.Body), &payload); err != nil || len(payload.Items) != 1 {
		t.Fatalf("unexpected payload: %s, err=%v", response.Body, err)
	}
	if response.Headers["x-aiops-function-version"] != "17" {
		t.Fatalf("expected release version header, got %q", response.Headers["x-aiops-function-version"])
	}
	if response.Headers["access-control-expose-headers"] != "x-aiops-function-version" {
		t.Fatalf("expected release header to be exposed through CORS")
	}
}

func TestLeaderboardAcceptsPathWhenResourceIsMissing(t *testing.T) {
	handler := NewHandler(&fakeStore{}, "*")
	response, err := handler.Handle(context.Background(), events.APIGatewayProxyRequest{
		HTTPMethod: "GET", Path: "/leaderboard",
	})
	if err != nil || response.StatusCode != 200 {
		t.Fatalf("expected path-only health invocation to return 200, got %d, err=%v", response.StatusCode, err)
	}
}

func TestStoreErrorIsReturned(t *testing.T) {
	handler := NewHandler(&fakeStore{err: errors.New("ddb unavailable")}, "*")
	response, err := handler.Handle(context.Background(), events.APIGatewayProxyRequest{
		HTTPMethod: "GET", Resource: "/leaderboard",
	})
	if response.StatusCode != 500 || err != nil {
		t.Fatalf("expected API-safe 500 without Lambda error, got %d, err=%v", response.StatusCode, err)
	}
}
