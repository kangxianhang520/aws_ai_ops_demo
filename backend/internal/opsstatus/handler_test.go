package opsstatus

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/agent"
)

type fakeCloudWatch struct{}

func (fakeCloudWatch) DescribeAlarms(context.Context, *cloudwatch.DescribeAlarmsInput, ...func(*cloudwatch.Options)) (*cloudwatch.DescribeAlarmsOutput, error) {
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	return &cloudwatch.DescribeAlarmsOutput{MetricAlarms: []cwtypes.MetricAlarm{
		{AlarmName: aws.String("aiops-dev-ok"), StateValue: cwtypes.StateValueOk, StateUpdatedTimestamp: &now},
		{AlarmName: aws.String("aiops-dev-api-5xx"), AlarmDescription: aws.String("API 异常"), StateValue: cwtypes.StateValueAlarm, StateReason: aws.String("5XX > 0"), StateUpdatedTimestamp: &now},
	}}, nil
}

type fakeCloudFormation struct{}

func (fakeCloudFormation) DescribeStacks(context.Context, *cloudformation.DescribeStacksInput, ...func(*cloudformation.Options)) (*cloudformation.DescribeStacksOutput, error) {
	updated := time.Date(2026, 7, 24, 11, 0, 0, 0, time.UTC)
	return &cloudformation.DescribeStacksOutput{Stacks: []cfntypes.Stack{{LastUpdatedTime: &updated}}}, nil
}

type fakeSSM struct{}

func (fakeSSM) GetParameters(_ context.Context, input *ssm.GetParametersInput, _ ...func(*ssm.Options)) (*ssm.GetParametersOutput, error) {
	return &ssm.GetParametersOutput{Parameters: []ssmtypes.Parameter{
		{Name: aws.String(input.Names[0]), Value: aws.String("abcdef012345")},
		{Name: aws.String(input.Names[1]), Value: aws.String("123456789abc")},
	}}, nil
}

type fakeIncidents struct{}

func (fakeIncidents) ListIncidents(context.Context) ([]agent.Incident, error) {
	return []agent.Incident{{
		AlarmName: "aiops-dev-api-5xx", Status: "open", Analysis: "最近部署导致错误增加",
		IssueNumber: 12, IssueURL: "https://github.com/acme/demo/issues/12",
		OpenedAt:            time.Date(2026, 7, 24, 11, 30, 0, 0, time.UTC),
		RollbackRecommended: true, RollbackTargetSHA: "123456789abc",
	}}, nil
}

func TestHandleReturnsOperationsSnapshot(t *testing.T) {
	handler := NewHandler(fakeCloudWatch{}, fakeCloudFormation{}, fakeSSM{}, fakeIncidents{},
		"aiops-dev-", "stack", "/current", "/previous", "acme/demo", "https://example.com")
	handler.now = func() time.Time { return time.Date(2026, 7, 24, 12, 5, 0, 0, time.UTC) }

	response, err := handler.Handle(context.Background(), events.APIGatewayProxyRequest{HTTPMethod: "GET"})
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 {
		t.Fatalf("status = %d, body = %s", response.StatusCode, response.Body)
	}
	var result Status
	if err := json.Unmarshal([]byte(response.Body), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Alarms) != 2 || result.Alarms[0].State != "ALARM" {
		t.Fatalf("alarms should be sorted with ALARM first: %#v", result.Alarms)
	}
	if len(result.Incidents) != 1 || !result.Incidents[0].RollbackRecommended || result.Incidents[0].IssueStatus != "open" {
		t.Fatalf("unexpected incidents: %#v", result.Incidents)
	}
	if result.Deployment.CurrentSHA != "abcdef012345" || result.Deployment.RepositoryURL != "https://github.com/acme/demo" {
		t.Fatalf("unexpected deployment: %#v", result.Deployment)
	}
}

func TestHandleRejectsUnsupportedMethod(t *testing.T) {
	handler := NewHandler(nil, nil, nil, nil, "", "", "", "", "", "*")
	response, err := handler.Handle(context.Background(), events.APIGatewayProxyRequest{HTTPMethod: "POST"})
	if err != nil || response.StatusCode != 405 {
		t.Fatalf("status = %d, err = %v", response.StatusCode, err)
	}
}
