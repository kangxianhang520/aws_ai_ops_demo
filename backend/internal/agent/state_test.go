package agent

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type fakeStateDynamo struct {
	putInput    *dynamodb.PutItemInput
	getOutput   *dynamodb.GetItemOutput
	updateInput *dynamodb.UpdateItemInput
	scanOutput  *dynamodb.ScanOutput
}

func (f *fakeStateDynamo) PutItem(_ context.Context, input *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.putInput = input
	return &dynamodb.PutItemOutput{}, nil
}

func (f *fakeStateDynamo) GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	if f.getOutput == nil {
		return &dynamodb.GetItemOutput{}, nil
	}
	return f.getOutput, nil
}

func (f *fakeStateDynamo) DeleteItem(context.Context, *dynamodb.DeleteItemInput, ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	return &dynamodb.DeleteItemOutput{}, nil
}

func (f *fakeStateDynamo) UpdateItem(_ context.Context, input *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	f.updateInput = input
	return &dynamodb.UpdateItemOutput{}, nil
}

func (f *fakeStateDynamo) Scan(context.Context, *dynamodb.ScanInput, ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error) {
	if f.scanOutput == nil {
		return &dynamodb.ScanOutput{}, nil
	}
	return f.scanOutput, nil
}

func TestOpenIncidentPersistsDashboardFields(t *testing.T) {
	client := &fakeStateDynamo{}
	store := NewStateStore(client, "state")
	opened := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	err := store.OpenIncident(context.Background(), Incident{
		AlarmName: "aiops-dev-api-5xx", IssueNumber: 12, IssueURL: "https://example.com/issues/12",
		OpenedAt: opened, Analysis: "deployment caused 5XX", RollbackRecommended: true,
		RollbackTargetSHA: "previous-sha",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := stringValue(client.putInput.Item["analysis"]); got != "deployment caused 5XX" {
		t.Fatalf("analysis = %q", got)
	}
	if got := stringValue(client.putInput.Item["rollbackTargetSha"]); got != "previous-sha" {
		t.Fatalf("rollbackTargetSha = %q", got)
	}
	if got := boolValue(client.putInput.Item["rollbackRecommended"]); !got {
		t.Fatal("rollback recommendation was not persisted")
	}
	if got := stringValue(client.putInput.Item["status"]); got != "open" {
		t.Fatalf("status = %q", got)
	}
}

func TestCloseIncidentRetainsRecoveredCardForSevenDays(t *testing.T) {
	client := &fakeStateDynamo{}
	store := NewStateStore(client, "state")
	now := time.Date(2026, 7, 24, 13, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	if err := store.CloseIncident(context.Background(), "aiops-dev-api-5xx"); err != nil {
		t.Fatal(err)
	}
	values := client.updateInput.ExpressionAttributeValues
	if got := stringValue(values[":status"]); got != "recovered" {
		t.Fatalf("status = %q", got)
	}
	if got := stringValue(values[":recovered"]); got != now.Format(time.RFC3339) {
		t.Fatalf("recoveredAt = %q", got)
	}
	expectedExpiry := now.Add(7 * 24 * time.Hour).Unix()
	if got := numberValue(values[":expires"]); got != expectedExpiry {
		t.Fatalf("expiresAt = %d, want %d", got, expectedExpiry)
	}
}

func TestIncidentListsSeparateOpenAndRecovered(t *testing.T) {
	client := &fakeStateDynamo{scanOutput: &dynamodb.ScanOutput{Items: []map[string]types.AttributeValue{
		incidentItem("active", "open", "", "active analysis"),
		incidentItem("fixed", "recovered", "2026-07-24T12:30:00Z", "fixed analysis"),
	}}}
	store := NewStateStore(client, "state")

	all, err := store.ListIncidents(context.Background())
	if err != nil || len(all) != 2 {
		t.Fatalf("all incidents = %#v, err = %v", all, err)
	}
	open, err := store.ListOpenIncidents(context.Background())
	if err != nil || len(open) != 1 || open[0].AlarmName != "active" {
		t.Fatalf("open incidents = %#v, err = %v", open, err)
	}
}

func TestRecoveredIncidentDoesNotBlockNextAlarm(t *testing.T) {
	client := &fakeStateDynamo{getOutput: &dynamodb.GetItemOutput{Item: incidentItem("fixed", "recovered", "2026-07-24T12:30:00Z", "fixed")}}
	store := NewStateStore(client, "state")
	incident, err := store.GetIncident(context.Background(), "fixed")
	if err != nil || incident != nil {
		t.Fatalf("recovered incident should be treated as closed, got %#v, err = %v", incident, err)
	}
}

func incidentItem(alarmName, status, recoveredAt, analysis string) map[string]types.AttributeValue {
	item := map[string]types.AttributeValue{
		"pk":          &types.AttributeValueMemberS{Value: "incident#" + alarmName},
		"status":      &types.AttributeValueMemberS{Value: status},
		"analysis":    &types.AttributeValueMemberS{Value: analysis},
		"openedAt":    &types.AttributeValueMemberS{Value: "2026-07-24T12:00:00Z"},
		"issueNumber": &types.AttributeValueMemberN{Value: "12"},
		"issueUrl":    &types.AttributeValueMemberS{Value: "https://example.com/issues/12"},
	}
	if recoveredAt != "" {
		item["recoveredAt"] = &types.AttributeValueMemberS{Value: recoveredAt}
	}
	return item
}

func stringValue(value types.AttributeValue) string {
	return value.(*types.AttributeValueMemberS).Value
}

func boolValue(value types.AttributeValue) bool {
	return value.(*types.AttributeValueMemberBOOL).Value
}

func numberValue(value types.AttributeValue) int64 {
	parsed, _ := strconv.ParseInt(value.(*types.AttributeValueMemberN).Value, 10, 64)
	return parsed
}
