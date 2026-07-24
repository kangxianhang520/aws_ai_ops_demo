package pretraffic

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codedeploy"
	cdtypes "github.com/aws/aws-sdk-go-v2/service/codedeploy/types"
	awslambda "github.com/aws/aws-sdk-go-v2/service/lambda"
)

type fakeLambda struct {
	output *awslambda.InvokeOutput
	err    error
	input  *awslambda.InvokeInput
}

func (f *fakeLambda) Invoke(_ context.Context, input *awslambda.InvokeInput, _ ...func(*awslambda.Options)) (*awslambda.InvokeOutput, error) {
	f.input = input
	return f.output, f.err
}

type fakeCodeDeploy struct {
	input *codedeploy.PutLifecycleEventHookExecutionStatusInput
	err   error
}

func (f *fakeCodeDeploy) PutLifecycleEventHookExecutionStatus(_ context.Context, input *codedeploy.PutLifecycleEventHookExecutionStatusInput, _ ...func(*codedeploy.Options)) (*codedeploy.PutLifecycleEventHookExecutionStatusOutput, error) {
	f.input = input
	return &codedeploy.PutLifecycleEventHookExecutionStatusOutput{}, f.err
}

func TestValidatorReportsSuccess(t *testing.T) {
	lambdaClient := &fakeLambda{output: &awslambda.InvokeOutput{Payload: []byte(`{"statusCode":200,"body":"[]"}`)}}
	deployClient := &fakeCodeDeploy{}
	validator := New(lambdaClient, deployClient, "arn:aws:lambda:us-east-1:123:function:leaderboard:7")
	err := validator.Handle(context.Background(), Event{DeploymentID: "d-123", LifecycleEventHookExecutionID: "hook-123"})
	if err != nil {
		t.Fatal(err)
	}
	if aws.ToString(lambdaClient.input.FunctionName) != "arn:aws:lambda:us-east-1:123:function:leaderboard:7" {
		t.Fatalf("function = %s", aws.ToString(lambdaClient.input.FunctionName))
	}
	if deployClient.input.Status != cdtypes.LifecycleEventStatusSucceeded {
		t.Fatalf("status = %s", deployClient.input.Status)
	}
}

func TestValidatorReportsFailure(t *testing.T) {
	lambdaClient := &fakeLambda{err: errors.New("invoke failed")}
	deployClient := &fakeCodeDeploy{}
	validator := New(lambdaClient, deployClient, "candidate")
	if err := validator.Handle(context.Background(), Event{DeploymentID: "d-123", LifecycleEventHookExecutionID: "hook-123"}); err != nil {
		t.Fatal(err)
	}
	if deployClient.input.Status != cdtypes.LifecycleEventStatusFailed {
		t.Fatalf("status = %s", deployClient.input.Status)
	}
}

func TestValidatorRejectsInvalidEvent(t *testing.T) {
	err := New(&fakeLambda{}, &fakeCodeDeploy{}, "candidate").Handle(context.Background(), Event{})
	if err == nil {
		t.Fatal("expected invalid event error")
	}
}
