package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/synthetics"
)

type CloudWatchAPI interface {
	GetMetricData(context.Context, *cloudwatch.GetMetricDataInput, ...func(*cloudwatch.Options)) (*cloudwatch.GetMetricDataOutput, error)
	DescribeAlarms(context.Context, *cloudwatch.DescribeAlarmsInput, ...func(*cloudwatch.Options)) (*cloudwatch.DescribeAlarmsOutput, error)
}

type LogsAPI interface {
	StartQuery(context.Context, *cloudwatchlogs.StartQueryInput, ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.StartQueryOutput, error)
	GetQueryResults(context.Context, *cloudwatchlogs.GetQueryResultsInput, ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.GetQueryResultsOutput, error)
}

type CloudFormationAPI interface {
	DescribeStackEvents(context.Context, *cloudformation.DescribeStackEventsInput, ...func(*cloudformation.Options)) (*cloudformation.DescribeStackEventsOutput, error)
}

type SyntheticsAPI interface {
	GetCanaryRuns(context.Context, *synthetics.GetCanaryRunsInput, ...func(*synthetics.Options)) (*synthetics.GetCanaryRunsOutput, error)
}

type SearchAPI interface {
	Search(context.Context, string, map[string]any) (string, error)
}

// AWSTools 汇集侦探的四把只读钥匙；所有底层权限都是 read-only，无权改动生产。
type AWSTools struct {
	metrics    CloudWatchAPI
	logs       LogsAPI
	cfn        CloudFormationAPI
	synthetics SyntheticsAPI
	search     SearchAPI
	env        ToolEnv
	now        func() time.Time
	sleep      func(time.Duration)
}

// ToolEnv 描述目标环境里可观测的资源名。
type ToolEnv struct {
	APIName                 string
	Stage                   string
	StackName               string
	CanaryName              string
	LeaderboardFunctionName string
	OpenSearchDomainName    string
	AWSAccountID            string
	AlarmPrefix             string
	LogGroups               map[string]string
}

func NewAWSTools(metrics CloudWatchAPI, logs LogsAPI, cfn CloudFormationAPI, syntheticsClient SyntheticsAPI, search SearchAPI, env ToolEnv) *AWSTools {
	return &AWSTools{metrics: metrics, logs: logs, cfn: cfn, synthetics: syntheticsClient, search: search, env: env, now: time.Now, sleep: time.Sleep}
}

func (t *AWSTools) Tools() []Tool {
	return []Tool{
		{
			Name:        "get_metrics",
			Description: "查看核心指标曲线：API 5XX、p90 延迟、排行榜 Lambda 错误、拨测成功率和 OpenSearch red 状态。返回按 5 分钟粒度的时间序列。",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"minutes": map[string]any{"type": "integer", "description": "回看窗口分钟数，默认 60，最大 360"},
				},
			},
			Run: t.getMetrics,
		},
		{
			Name:        "query_logs",
			Description: "用 CloudWatch Logs Insights 检索服务日志，可选关键字过滤，返回最近的匹配日志行。",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"source":  map[string]any{"type": "string", "enum": []string{"leaderboard", "notifier"}, "description": "日志来源服务"},
					"pattern": map[string]any{"type": "string", "description": "可选关键字，如 error、panic"},
					"minutes": map[string]any{"type": "integer", "description": "回看窗口分钟数，默认 60"},
				},
				"required": []string{"source"},
			},
			Run: t.queryLogs,
		},
		{
			Name:        "search_telemetry",
			Description: "在 OpenSearch 中检索清洗后的前端业务事件和异常，按 occurredAt 倒序返回最多 30 条。",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"pattern": map[string]any{"type": "string", "description": "可选检索词，如 frontend_error、game_over 或错误文本"},
					"minutes": map[string]any{"type": "integer", "description": "回看窗口分钟数，默认 60，最大 1440"},
				},
			},
			Run: t.searchTelemetry,
		},
		{
			Name:        "get_recent_deployments",
			Description: "查看最近谁发过版：CloudFormation 栈最近的变更事件。相当大比例的事故来自刚上线的新版本。",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"hours": map[string]any{"type": "integer", "description": "回看小时数，默认 24，最大 168"},
				},
			},
			Run: t.getRecentDeployments,
		},
		{
			Name:        "get_service_status",
			Description: "摸一下服务还剩几口气：所有告警的当前状态 + 最近三次拨测结果。",
			Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
			Run:         t.getServiceStatus,
		},
	}
}

func (t *AWSTools) searchTelemetry(ctx context.Context, raw json.RawMessage) (string, error) {
	if t.search == nil {
		return "", fmt.Errorf("OpenSearch is not configured")
	}
	var input struct {
		Pattern string `json:"pattern"`
		Minutes int    `json:"minutes"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		return "", fmt.Errorf("invalid input: %w", err)
	}
	minutes := clamp(input.Minutes, 5, 1440, 60)
	filters := []any{map[string]any{"range": map[string]any{"occurredAt": map[string]any{"gte": fmt.Sprintf("now-%dm", minutes), "lte": "now"}}}}
	boolQuery := map[string]any{"filter": filters}
	if strings.TrimSpace(input.Pattern) != "" {
		boolQuery["must"] = []any{map[string]any{"multi_match": map[string]any{
			"query": strings.TrimSpace(input.Pattern), "fields": []string{"type^3", "page", "attributes.*"},
		}}}
	}
	result, err := t.search.Search(ctx, "telemetry-*", map[string]any{
		"size":    30,
		"sort":    []any{map[string]any{"occurredAt": map[string]string{"order": "desc"}}},
		"_source": []string{"requestId", "sessionId", "type", "occurredAt", "page", "attributes", "sourceKey"},
		"query":   map[string]any{"bool": boolQuery},
	})
	if err != nil {
		return "", err
	}
	const maxToolResult = 60_000
	if len(result) > maxToolResult {
		result = result[:maxToolResult] + "\n… OpenSearch 结果已截断"
	}
	return result, nil
}

func (t *AWSTools) getMetrics(ctx context.Context, raw json.RawMessage) (string, error) {
	var input struct {
		Minutes int `json:"minutes"`
	}
	_ = json.Unmarshal(raw, &input)
	minutes := clamp(input.Minutes, 10, 360, 60)
	end := t.now()
	start := end.Add(-time.Duration(minutes) * time.Minute)
	apiDims := []cwtypes.Dimension{
		{Name: aws.String("ApiName"), Value: aws.String(t.env.APIName)},
		{Name: aws.String("Stage"), Value: aws.String(t.env.Stage)},
	}
	queries := []cwtypes.MetricDataQuery{
		metricQuery("api_5xx", "AWS/ApiGateway", "5XXError", "Sum", apiDims),
		metricQuery("api_latency_p90", "AWS/ApiGateway", "Latency", "p90", apiDims),
		metricQuery("leaderboard_errors", "AWS/Lambda", "Errors", "Sum",
			[]cwtypes.Dimension{{Name: aws.String("FunctionName"), Value: aws.String(t.env.LeaderboardFunctionName)}}),
		metricQuery("opensearch_red", "AWS/ES", "ClusterStatus.red", "Maximum",
			[]cwtypes.Dimension{
				{Name: aws.String("DomainName"), Value: aws.String(t.env.OpenSearchDomainName)},
				{Name: aws.String("ClientId"), Value: aws.String(t.env.AWSAccountID)},
			}),
		metricQuery("canary_success", "CloudWatchSynthetics", "SuccessPercent", "Average",
			[]cwtypes.Dimension{{Name: aws.String("CanaryName"), Value: aws.String(t.env.CanaryName)}}),
	}
	result, err := t.metrics.GetMetricData(ctx, &cloudwatch.GetMetricDataInput{
		StartTime: aws.Time(start), EndTime: aws.Time(end), MetricDataQueries: queries,
	})
	if err != nil {
		return "", fmt.Errorf("get metric data: %w", err)
	}
	series := map[string][]map[string]any{}
	for _, item := range result.MetricDataResults {
		points := make([]map[string]any, 0, len(item.Values))
		for i := range item.Values {
			points = append(points, map[string]any{
				"t": item.Timestamps[i].UTC().Format("15:04"),
				"v": item.Values[i],
			})
		}
		series[aws.ToString(item.Id)] = points
	}
	return encodeJSON(map[string]any{"windowMinutes": minutes, "series": series})
}

func (t *AWSTools) queryLogs(ctx context.Context, raw json.RawMessage) (string, error) {
	var input struct {
		Source  string `json:"source"`
		Pattern string `json:"pattern"`
		Minutes int    `json:"minutes"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		return "", fmt.Errorf("invalid input: %w", err)
	}
	logGroup, ok := t.env.LogGroups[input.Source]
	if !ok {
		return "", fmt.Errorf("unknown log source %q", input.Source)
	}
	minutes := clamp(input.Minutes, 5, 360, 60)
	query := "fields @timestamp, @message | sort @timestamp desc | limit 50"
	if input.Pattern != "" {
		sanitized := strings.ReplaceAll(input.Pattern, "/", " ")
		query = fmt.Sprintf("fields @timestamp, @message | filter @message like /%s/ | sort @timestamp desc | limit 50", sanitized)
	}
	end := t.now()
	started, err := t.logs.StartQuery(ctx, &cloudwatchlogs.StartQueryInput{
		LogGroupName: aws.String(logGroup),
		StartTime:    aws.Int64(end.Add(-time.Duration(minutes) * time.Minute).Unix()),
		EndTime:      aws.Int64(end.Unix()),
		QueryString:  aws.String(query),
	})
	if err != nil {
		return "", fmt.Errorf("start logs query: %w", err)
	}
	for attempt := 0; attempt < 15; attempt++ {
		t.sleep(time.Second)
		results, pollErr := t.logs.GetQueryResults(ctx, &cloudwatchlogs.GetQueryResultsInput{QueryId: started.QueryId})
		if pollErr != nil {
			return "", fmt.Errorf("poll logs query: %w", pollErr)
		}
		switch results.Status {
		case "Complete":
			lines := make([]string, 0, len(results.Results))
			for _, row := range results.Results {
				timestamp, message := "", ""
				for _, field := range row {
					switch aws.ToString(field.Field) {
					case "@timestamp":
						timestamp = aws.ToString(field.Value)
					case "@message":
						message = aws.ToString(field.Value)
					}
				}
				lines = append(lines, timestamp+" "+strings.TrimSpace(message))
			}
			if len(lines) == 0 {
				return "没有匹配的日志。", nil
			}
			return strings.Join(lines, "\n"), nil
		case "Failed", "Cancelled", "Timeout":
			return "", fmt.Errorf("logs query ended with status %s", results.Status)
		}
	}
	return "", fmt.Errorf("logs query did not finish in time")
}

func (t *AWSTools) getRecentDeployments(ctx context.Context, raw json.RawMessage) (string, error) {
	var input struct {
		Hours int `json:"hours"`
	}
	_ = json.Unmarshal(raw, &input)
	hours := clamp(input.Hours, 1, 168, 24)
	cutoff := t.now().Add(-time.Duration(hours) * time.Hour)
	result, err := t.cfn.DescribeStackEvents(ctx, &cloudformation.DescribeStackEventsInput{StackName: aws.String(t.env.StackName)})
	if err != nil {
		return "", fmt.Errorf("describe stack events: %w", err)
	}
	lines := make([]string, 0, 20)
	for _, event := range result.StackEvents {
		if event.Timestamp == nil || event.Timestamp.Before(cutoff) {
			continue
		}
		status := string(event.ResourceStatus)
		if !strings.Contains(status, "COMPLETE") && !strings.Contains(status, "FAILED") {
			continue
		}
		line := fmt.Sprintf("%s %s %s", event.Timestamp.UTC().Format("01-02 15:04"), aws.ToString(event.LogicalResourceId), status)
		if reason := aws.ToString(event.ResourceStatusReason); reason != "" {
			line += " (" + reason + ")"
		}
		lines = append(lines, line)
		if len(lines) >= 20 {
			break
		}
	}
	if len(lines) == 0 {
		return fmt.Sprintf("最近 %d 小时栈 %s 没有部署变更。", hours, t.env.StackName), nil
	}
	return strings.Join(lines, "\n"), nil
}

func (t *AWSTools) getServiceStatus(ctx context.Context, _ json.RawMessage) (string, error) {
	alarms, err := t.metrics.DescribeAlarms(ctx, &cloudwatch.DescribeAlarmsInput{AlarmNamePrefix: aws.String(t.env.AlarmPrefix)})
	if err != nil {
		return "", fmt.Errorf("describe alarms: %w", err)
	}
	lines := make([]string, 0, len(alarms.MetricAlarms)+4)
	for _, alarm := range alarms.MetricAlarms {
		lines = append(lines, fmt.Sprintf("告警 %s：%s（%s）", aws.ToString(alarm.AlarmName), string(alarm.StateValue), aws.ToString(alarm.StateReason)))
	}
	runs, err := t.synthetics.GetCanaryRuns(ctx, &synthetics.GetCanaryRunsInput{Name: aws.String(t.env.CanaryName), MaxResults: aws.Int32(3)})
	if err != nil {
		lines = append(lines, "拨测记录读取失败: "+err.Error())
	} else {
		for _, run := range runs.CanaryRuns {
			state, reason, at := "", "", ""
			if run.Status != nil {
				state, reason = string(run.Status.State), aws.ToString(run.Status.StateReason)
			}
			if run.Timeline != nil && run.Timeline.Started != nil {
				at = run.Timeline.Started.UTC().Format("01-02 15:04")
			}
			lines = append(lines, strings.TrimSpace(fmt.Sprintf("拨测 %s：%s %s", at, state, reason)))
		}
	}
	return strings.Join(lines, "\n"), nil
}

// ErrorTrend 供巡检模式使用：最近三个 10 分钟窗口的 API 5XX 数量，用来发现"悄悄爬坡"。
func (t *AWSTools) ErrorTrend(ctx context.Context) ([]float64, error) {
	end := t.now()
	result, err := t.metrics.GetMetricData(ctx, &cloudwatch.GetMetricDataInput{
		StartTime: aws.Time(end.Add(-30 * time.Minute)),
		EndTime:   aws.Time(end),
		MetricDataQueries: []cwtypes.MetricDataQuery{{
			Id: aws.String("trend"),
			MetricStat: &cwtypes.MetricStat{
				Metric: &cwtypes.Metric{
					Namespace:  aws.String("AWS/ApiGateway"),
					MetricName: aws.String("5XXError"),
					Dimensions: []cwtypes.Dimension{
						{Name: aws.String("ApiName"), Value: aws.String(t.env.APIName)},
						{Name: aws.String("Stage"), Value: aws.String(t.env.Stage)},
					},
				},
				Period: aws.Int32(600),
				Stat:   aws.String("Sum"),
			},
		}},
		ScanBy: cwtypes.ScanByTimestampAscending,
	})
	if err != nil {
		return nil, fmt.Errorf("error trend: %w", err)
	}
	if len(result.MetricDataResults) == 0 {
		return nil, nil
	}
	return result.MetricDataResults[0].Values, nil
}

// AlarmState 供恢复复检使用：确认告警当前的真实状态。
func (t *AWSTools) AlarmState(ctx context.Context, alarmName string) (string, error) {
	result, err := t.metrics.DescribeAlarms(ctx, &cloudwatch.DescribeAlarmsInput{AlarmNames: []string{alarmName}})
	if err != nil {
		return "", fmt.Errorf("describe alarm %s: %w", alarmName, err)
	}
	if len(result.MetricAlarms) == 0 {
		return "", fmt.Errorf("alarm %s not found", alarmName)
	}
	return string(result.MetricAlarms[0].StateValue), nil
}

func metricQuery(id, namespace, metric, stat string, dims []cwtypes.Dimension) cwtypes.MetricDataQuery {
	return cwtypes.MetricDataQuery{
		Id: aws.String(id),
		MetricStat: &cwtypes.MetricStat{
			Metric: &cwtypes.Metric{Namespace: aws.String(namespace), MetricName: aws.String(metric), Dimensions: dims},
			Period: aws.Int32(300),
			Stat:   aws.String(stat),
		},
	}
}

func clamp(value, min, max, fallback int) int {
	if value == 0 {
		return fallback
	}
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}

func encodeJSON(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode tool result: %w", err)
	}
	return string(encoded), nil
}
