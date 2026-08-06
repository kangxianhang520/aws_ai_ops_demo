package rollback

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
)

type fakeConfirmStore struct{ request *Request }

func (f *fakeConfirmStore) Get(_ context.Context, _ string) (*Request, error) { return f.request, nil }
func (f *fakeConfirmStore) Claim(_ context.Context, _ string) (bool, error) {
	if f.request.Status != StatusPending {
		return false, nil
	}
	f.request.Status = StatusDispatching
	return true, nil
}
func (f *fakeConfirmStore) Complete(_ context.Context, _ string) error {
	f.request.Status = StatusDispatched
	return nil
}
func (f *fakeConfirmStore) Release(_ context.Context, _ string) error {
	f.request.Status = StatusPending
	return nil
}

type fakeDispatcher struct{ calls int }

func (f *fakeDispatcher) Configured() bool                                    { return true }
func (f *fakeDispatcher) DispatchRollback(_ context.Context, _ Request) error { f.calls++; return nil }

func TestConfirmationRequiresPostAndIsOneTime(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	expires := now.Add(15 * time.Minute)
	store := &fakeConfirmStore{request: &Request{ID: "r1", AlarmName: "api-5xx", TargetSHA: "0123456789abcdef0123456789abcdef01234567", Environment: "dev", Status: StatusPending, ExpiresAt: expires}}
	dispatcher := &fakeDispatcher{}
	handler := NewHandler(store, dispatcher, "secret")
	handler.now = func() time.Time { return now }
	query := map[string]string{"id": "r1", "expires": strconv.FormatInt(expires.Unix(), 10), "sig": Sign("r1", expires.Unix(), "secret")}

	preview, err := handler.Handle(context.Background(), events.APIGatewayProxyRequest{HTTPMethod: http.MethodGet, QueryStringParameters: query})
	if err != nil || preview.StatusCode != http.StatusOK || dispatcher.calls != 0 {
		t.Fatalf("GET must only preview, response=%d calls=%d err=%v", preview.StatusCode, dispatcher.calls, err)
	}
	confirmed, err := handler.Handle(context.Background(), events.APIGatewayProxyRequest{HTTPMethod: http.MethodPost, QueryStringParameters: query})
	if err != nil || confirmed.StatusCode != http.StatusAccepted || dispatcher.calls != 1 {
		t.Fatalf("POST must dispatch once, response=%d calls=%d err=%v", confirmed.StatusCode, dispatcher.calls, err)
	}
	replay, err := handler.Handle(context.Background(), events.APIGatewayProxyRequest{HTTPMethod: http.MethodPost, QueryStringParameters: query})
	if err != nil || replay.StatusCode != http.StatusConflict || dispatcher.calls != 1 {
		t.Fatalf("replay must be rejected, response=%d calls=%d err=%v", replay.StatusCode, dispatcher.calls, err)
	}
}

func TestConfirmationNormalizesSigningSecretWhitespace(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	expires := now.Add(15 * time.Minute)
	store := &fakeConfirmStore{request: &Request{
		ID: "r2", Status: StatusPending, ExpiresAt: expires,
	}}
	handler := NewHandler(store, &fakeDispatcher{}, "  secret-with-newline\n")
	handler.now = func() time.Time { return now }
	query := map[string]string{
		"id":      "r2",
		"expires": strconv.FormatInt(expires.Unix(), 10),
		"sig":     Sign("r2", expires.Unix(), "secret-with-newline"),
	}

	response, err := handler.Handle(context.Background(), events.APIGatewayProxyRequest{
		HTTPMethod: http.MethodGet, QueryStringParameters: query,
	})
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("trimmed signing secret must verify, response=%d err=%v", response.StatusCode, err)
	}
}
