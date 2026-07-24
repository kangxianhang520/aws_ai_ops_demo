package pretraffic

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codedeploy"
	cdtypes "github.com/aws/aws-sdk-go-v2/service/codedeploy/types"
	awslambda "github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
)

type Event struct {
	DeploymentID                  string `json:"DeploymentId"`
	LifecycleEventHookExecutionID string `json:"LifecycleEventHookExecutionId"`
}

type LambdaAPI interface {
	Invoke(context.Context, *awslambda.InvokeInput, ...func(*awslambda.Options)) (*awslambda.InvokeOutput, error)
}

type CodeDeployAPI interface {
	PutLifecycleEventHookExecutionStatus(context.Context, *codedeploy.PutLifecycleEventHookExecutionStatusInput, ...func(*codedeploy.Options)) (*codedeploy.PutLifecycleEventHookExecutionStatusOutput, error)
}

// Validator 在任何生产流量切到新版本前，直接调用候选版本验证排行榜 GET 契约。
// 验证结果必须回报 CodeDeploy；Failed 会立即中止发布并保留旧别名版本。
type Validator struct {
	lambda        LambdaAPI
	codeDeploy    CodeDeployAPI
	targetVersion string
}

func New(lambdaClient LambdaAPI, codeDeployClient CodeDeployAPI, targetVersion string) *Validator {
	return &Validator{lambda: lambdaClient, codeDeploy: codeDeployClient, targetVersion: targetVersion}
}

func (v *Validator) Handle(ctx context.Context, event Event) error {
	if event.DeploymentID == "" || event.LifecycleEventHookExecutionID == "" {
		return fmt.Errorf("invalid CodeDeploy hook event")
	}
	status := cdtypes.LifecycleEventStatusSucceeded
	if err := v.validateCandidate(ctx); err != nil {
		status = cdtypes.LifecycleEventStatusFailed
		log.Printf("candidate validation failed: %v", err)
	}
	_, err := v.codeDeploy.PutLifecycleEventHookExecutionStatus(ctx, &codedeploy.PutLifecycleEventHookExecutionStatusInput{
		DeploymentId:                  aws.String(event.DeploymentID),
		LifecycleEventHookExecutionId: aws.String(event.LifecycleEventHookExecutionID),
		Status:                        status,
	})
	if err != nil {
		return fmt.Errorf("report CodeDeploy hook status: %w", err)
	}
	log.Printf("reported pre-traffic validation status=%s target=%s", status, v.targetVersion)
	return nil
}

func (v *Validator) validateCandidate(ctx context.Context) error {
	if v.targetVersion == "" {
		return fmt.Errorf("TARGET_FUNCTION_VERSION is required")
	}
	payload, err := json.Marshal(events.APIGatewayProxyRequest{
		HTTPMethod:            "GET",
		Path:                  "/leaderboard",
		QueryStringParameters: map[string]string{"limit": "1"},
	})
	if err != nil {
		return fmt.Errorf("encode validation request: %w", err)
	}
	result, err := v.lambda.Invoke(ctx, &awslambda.InvokeInput{
		FunctionName:   aws.String(v.targetVersion),
		InvocationType: lambdatypes.InvocationTypeRequestResponse,
		Payload:        payload,
	})
	if err != nil {
		return fmt.Errorf("invoke candidate: %w", err)
	}
	if result.FunctionError != nil {
		return fmt.Errorf("candidate returned function error: %s", aws.ToString(result.FunctionError))
	}
	var response events.APIGatewayProxyResponse
	if err := json.Unmarshal(result.Payload, &response); err != nil {
		return fmt.Errorf("decode candidate response: %w", err)
	}
	if response.StatusCode != 200 {
		return fmt.Errorf("candidate returned HTTP %d: %s", response.StatusCode, response.Body)
	}
	return nil
}
