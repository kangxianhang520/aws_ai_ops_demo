package opsstatus

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/agent"
)

type CloudWatchAPI interface {
	DescribeAlarms(context.Context, *cloudwatch.DescribeAlarmsInput, ...func(*cloudwatch.Options)) (*cloudwatch.DescribeAlarmsOutput, error)
}

type CloudFormationAPI interface {
	DescribeStacks(context.Context, *cloudformation.DescribeStacksInput, ...func(*cloudformation.Options)) (*cloudformation.DescribeStacksOutput, error)
}

type SSMAPI interface {
	GetParameters(context.Context, *ssm.GetParametersInput, ...func(*ssm.Options)) (*ssm.GetParametersOutput, error)
}

type IncidentReader interface {
	ListIncidents(context.Context) ([]agent.Incident, error)
}

type Alarm struct {
	Name        string `json:"name"`
	State       string `json:"state"`
	Description string `json:"description"`
	Reason      string `json:"reason"`
	UpdatedAt   string `json:"updatedAt"`
}

type Incident struct {
	AlarmName           string `json:"alarmName"`
	Status              string `json:"status"`
	Analysis            string `json:"analysis"`
	IssueNumber         int    `json:"issueNumber"`
	IssueURL            string `json:"issueUrl"`
	IssueStatus         string `json:"issueStatus"`
	OpenedAt            string `json:"openedAt"`
	RecoveredAt         string `json:"recoveredAt,omitempty"`
	RollbackRecommended bool   `json:"rollbackRecommended"`
	RollbackTargetSHA   string `json:"rollbackTargetSha,omitempty"`
}

type Deployment struct {
	CurrentSHA    string `json:"currentSha"`
	PreviousSHA   string `json:"previousSha"`
	DeployedAt    string `json:"deployedAt"`
	RepositoryURL string `json:"repositoryUrl"`
}

type Status struct {
	GeneratedAt string     `json:"generatedAt"`
	Alarms      []Alarm    `json:"alarms"`
	Incidents   []Incident `json:"incidents"`
	Deployment  Deployment `json:"deployment"`
}

type Handler struct {
	cloudwatch     CloudWatchAPI
	cloudformation CloudFormationAPI
	ssm            SSMAPI
	incidents      IncidentReader
	alarmPrefix    string
	stackName      string
	currentParam   string
	previousParam  string
	repository     string
	corsOrigin     string
	now            func() time.Time
}

func NewHandler(cw CloudWatchAPI, cfn CloudFormationAPI, parameters SSMAPI, incidents IncidentReader, alarmPrefix, stackName, currentParam, previousParam, repository, corsOrigin string) *Handler {
	if corsOrigin == "" {
		corsOrigin = "*"
	}
	return &Handler{
		cloudwatch: cw, cloudformation: cfn, ssm: parameters, incidents: incidents,
		alarmPrefix: alarmPrefix, stackName: stackName, currentParam: currentParam,
		previousParam: previousParam, repository: repository, corsOrigin: corsOrigin, now: time.Now,
	}
}

func (h *Handler) Handle(ctx context.Context, request events.APIGatewayProxyRequest) (events.APIGatewayProxyResponse, error) {
	if request.HTTPMethod == "OPTIONS" {
		return h.response(204, map[string]any{}), nil
	}
	if request.HTTPMethod != "GET" {
		return h.response(405, map[string]any{"message": "方法不允许"}), nil
	}
	status, err := h.load(ctx)
	if err != nil {
		log.Printf("load operations status: %v", err)
		return h.response(502, map[string]any{"message": "运维状态暂时不可用"}), nil
	}
	return h.response(200, status), nil
}

func (h *Handler) load(ctx context.Context) (Status, error) {
	alarms, err := h.loadAlarms(ctx)
	if err != nil {
		return Status{}, err
	}
	incidents, err := h.loadIncidents(ctx)
	if err != nil {
		return Status{}, err
	}
	deployment, err := h.loadDeployment(ctx)
	if err != nil {
		return Status{}, err
	}
	return Status{
		GeneratedAt: h.now().UTC().Format(time.RFC3339),
		Alarms:      alarms, Incidents: incidents, Deployment: deployment,
	}, nil
}

func (h *Handler) loadAlarms(ctx context.Context) ([]Alarm, error) {
	alarms := []Alarm{}
	var token *string
	for {
		result, err := h.cloudwatch.DescribeAlarms(ctx, &cloudwatch.DescribeAlarmsInput{
			AlarmNamePrefix: aws.String(h.alarmPrefix), NextToken: token,
		})
		if err != nil {
			return nil, fmt.Errorf("describe alarms: %w", err)
		}
		for _, item := range result.MetricAlarms {
			updatedAt := ""
			if item.StateUpdatedTimestamp != nil {
				updatedAt = item.StateUpdatedTimestamp.UTC().Format(time.RFC3339)
			}
			alarms = append(alarms, Alarm{
				Name: aws.ToString(item.AlarmName), State: string(item.StateValue),
				Description: aws.ToString(item.AlarmDescription), Reason: aws.ToString(item.StateReason),
				UpdatedAt: updatedAt,
			})
		}
		if result.NextToken == nil || aws.ToString(result.NextToken) == "" {
			break
		}
		token = result.NextToken
	}
	sort.Slice(alarms, func(i, j int) bool {
		if alarms[i].State != alarms[j].State {
			return alarmPriority(alarms[i].State) < alarmPriority(alarms[j].State)
		}
		return alarms[i].Name < alarms[j].Name
	})
	return alarms, nil
}

func (h *Handler) loadIncidents(ctx context.Context) ([]Incident, error) {
	items, err := h.incidents.ListIncidents(ctx)
	if err != nil {
		return nil, fmt.Errorf("list incidents: %w", err)
	}
	incidents := make([]Incident, 0, len(items))
	for _, item := range items {
		status := item.Status
		if status == "" {
			status = "open"
		}
		issueStatus := ""
		if item.IssueNumber > 0 {
			issueStatus = status
		}
		incidents = append(incidents, Incident{
			AlarmName: item.AlarmName, Status: status, Analysis: item.Analysis,
			IssueNumber: item.IssueNumber, IssueURL: item.IssueURL, IssueStatus: issueStatus,
			OpenedAt: formatTime(item.OpenedAt), RecoveredAt: formatTime(item.RecoveredAt),
			RollbackRecommended: item.RollbackRecommended, RollbackTargetSHA: item.RollbackTargetSHA,
		})
	}
	sort.Slice(incidents, func(i, j int) bool {
		if incidents[i].Status != incidents[j].Status {
			return incidents[i].Status == "open"
		}
		return incidents[i].OpenedAt > incidents[j].OpenedAt
	})
	return incidents, nil
}

func (h *Handler) loadDeployment(ctx context.Context) (Deployment, error) {
	result, err := h.ssm.GetParameters(ctx, &ssm.GetParametersInput{Names: []string{h.currentParam, h.previousParam}})
	if err != nil {
		return Deployment{}, fmt.Errorf("read deployment parameters: %w", err)
	}
	values := map[string]string{}
	for _, parameter := range result.Parameters {
		values[aws.ToString(parameter.Name)] = aws.ToString(parameter.Value)
	}
	stacks, err := h.cloudformation.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(h.stackName)})
	if err != nil {
		return Deployment{}, fmt.Errorf("describe stack: %w", err)
	}
	deployedAt := ""
	if len(stacks.Stacks) > 0 {
		when := stacks.Stacks[0].LastUpdatedTime
		if when == nil {
			when = stacks.Stacks[0].CreationTime
		}
		if when != nil {
			deployedAt = when.UTC().Format(time.RFC3339)
		}
	}
	repositoryURL := ""
	if h.repository != "" {
		repositoryURL = "https://github.com/" + strings.Trim(h.repository, "/")
	}
	return Deployment{
		CurrentSHA: values[h.currentParam], PreviousSHA: values[h.previousParam],
		DeployedAt: deployedAt, RepositoryURL: repositoryURL,
	}, nil
}

func (h *Handler) response(statusCode int, payload any) events.APIGatewayProxyResponse {
	body, _ := json.Marshal(payload)
	return events.APIGatewayProxyResponse{
		StatusCode: statusCode, Body: string(body),
		Headers: map[string]string{
			"content-type":                "application/json; charset=utf-8",
			"access-control-allow-origin": h.corsOrigin,
		},
	}
}

func alarmPriority(state string) int {
	switch state {
	case "ALARM":
		return 0
	case "INSUFFICIENT_DATA":
		return 1
	default:
		return 2
	}
}

func formatTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}
