package agent

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode"

	"github.com/aws/aws-lambda-go/events"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/notify"
	"github.com/yingcai/aws-ai-ops-demo/backend/internal/rollback"
)

const systemPrompt = `你是 AI Ops 侦探，负责云上小游戏平台（API Gateway + SQS + Lambda + S3 + DynamoDB + OpenSearch + CloudFront）的故障诊断。
你只有只读权限：查指标、查 Lambda 日志、检索 OpenSearch 业务事件、查最近发版、查服务状态。你无权改动生产，回滚等操作只能作为建议。
诊断思路：相当大比例的事故来自刚上线的新版本，优先查最近部署；再用指标和日志相互印证。
最终回答用中文 markdown，必须包含四节：**根因**（最可能的原因，说明置信度）、**证据**（引用你查到的具体数据）、**建议**（按优先级排列）、**回滚判断**（只写“建议”或“不建议”；仅在证据指向最近发版时建议回滚）。回答控制在 400 字以内。`

const patrolPrompt = `你是 AI Ops 侦探，正在做日常巡街（当前没有触发告警）。监控发现 API 5XX 错误率有爬坡迹象：%v。
请用工具核实这是不是正在变坏的苗头。最终回答用中文 markdown，包含：**观察**、**判断**（是否需要人工关注）、**建议**。控制在 300 字以内。`

// Investigator / Messenger / IssueTracker / StatusReader 抽象出可注入的依赖，便于测试。
type Investigator interface {
	Investigate(ctx context.Context, system, prompt string) (string, error)
}

type Messenger interface {
	Configured() bool
	Send(ctx context.Context, card notify.Card) error
}

type IssueTracker interface {
	Configured() bool
	CreateIssue(ctx context.Context, title, body string, labels []string) (Issue, error)
	CloseIssue(ctx context.Context, number int, comment string) error
}

type StatusReader interface {
	AlarmState(ctx context.Context, alarmName string) (string, error)
	ErrorTrend(ctx context.Context) ([]float64, error)
}

type StateAPI interface {
	Claim(ctx context.Context, key string, ttl time.Duration) (bool, error)
	Release(ctx context.Context, key string) error
	OpenIncident(ctx context.Context, incident Incident) error
	GetIncident(ctx context.Context, alarmName string) (*Incident, error)
	CloseIncident(ctx context.Context, alarmName string) error
	MarkEscalated(ctx context.Context, alarmName string) error
	ListOpenIncidents(ctx context.Context) ([]Incident, error)
}

type RollbackPlanner interface {
	Propose(ctx context.Context, alarmName string, issueNumber int) (rollback.Proposal, error)
}

type Handler struct {
	engine        Investigator
	messenger     Messenger
	issues        IssueTracker
	status        StatusReader
	state         StateAPI
	rollback      RollbackPlanner
	environment   string
	escalateAfter time.Duration
	now           func() time.Time
}

func NewHandler(engine Investigator, messenger Messenger, issues IssueTracker, status StatusReader, state StateAPI, environment string, planners ...RollbackPlanner) *Handler {
	handler := &Handler{
		engine: engine, messenger: messenger, issues: issues, status: status, state: state,
		environment: environment, escalateAfter: 30 * time.Minute, now: time.Now,
	}
	if len(planners) > 0 {
		handler.rollback = planners[0]
	}
	return handler
}

// HandleSQS 消费告警队列（架构图：SQS 队列 → Lambda 消费，requestId 幂等）。
func (h *Handler) HandleSQS(ctx context.Context, event events.SQSEvent) error {
	for _, record := range event.Records {
		alarm, err := notify.ParseAlarm(record.Body)
		if err != nil {
			log.Printf("skip non-alarm queue message %s: %v", record.MessageId, err)
			continue
		}
		// 幂等键取"告警 + 状态 + 状态变化时间"：SNS 重投、SQS 重试都只处理一次。
		key := alarm.AlarmName + "#" + alarm.NewStateValue + "#" + alarm.StateChangeTime
		claimed, err := h.state.Claim(ctx, key, 24*time.Hour)
		if err != nil {
			return err
		}
		if !claimed {
			log.Printf("duplicate event %s, skipped", key)
			continue
		}
		switch alarm.NewStateValue {
		case "ALARM":
			err = h.investigate(ctx, alarm)
		case "OK":
			err = h.resolve(ctx, alarm)
		default:
			log.Printf("ignore state %s for %s", alarm.NewStateValue, alarm.AlarmName)
		}
		if err != nil {
			// 处理失败要归还幂等钥匙，否则 SQS 重试会被挡住、消息名存实亡。
			if releaseErr := h.state.Release(ctx, key); releaseErr != nil {
				log.Printf("release claim %s failed: %v", key, releaseErr)
			}
			return err
		}
	}
	return nil
}

// investigate：警报一响侦探开工——诊断、立案开单、钉钉补第二条根因消息。
func (h *Handler) investigate(ctx context.Context, alarm notify.AlarmMessage) error {
	existing, err := h.state.GetIncident(ctx, alarm.AlarmName)
	if err != nil {
		return err
	}
	if existing != nil {
		// 同类问题不重复开单。
		log.Printf("incident for %s already open (issue #%d), skip", alarm.AlarmName, existing.IssueNumber)
		return nil
	}
	// 不同状态变化时间会产生不同的事件幂等键；再用告警级锁封住并发开单窗口。
	lockKey := "incident-lock#" + alarm.AlarmName
	locked, err := h.state.Claim(ctx, lockKey, 7*24*time.Hour)
	if err != nil {
		return err
	}
	if !locked {
		log.Printf("incident for %s is already being investigated, skip", alarm.AlarmName)
		return nil
	}
	completed := false
	defer func() {
		if !completed {
			if releaseErr := h.state.Release(ctx, lockKey); releaseErr != nil {
				log.Printf("release incident lock %s failed: %v", lockKey, releaseErr)
			}
		}
	}()
	// 锁外的第一次读取用于快速返回；锁内复读保证两个并发事件只有一个能立案。
	existing, err = h.state.GetIncident(ctx, alarm.AlarmName)
	if err != nil {
		return err
	}
	if existing != nil {
		completed = true
		return nil
	}
	prompt := fmt.Sprintf("告警 %s 刚刚触发。\n描述：%s\n原因：%s\n时间：%s\n请诊断根因。",
		alarm.AlarmName, alarm.AlarmDescription, alarm.NewStateReason, alarm.StateChangeTime)
	analysis, err := h.engine.Investigate(ctx, systemPrompt, prompt)
	if err != nil {
		return fmt.Errorf("investigate %s: %w", alarm.AlarmName, err)
	}
	incident := Incident{AlarmName: alarm.AlarmName, OpenedAt: h.now(), Status: "open", Analysis: analysis}
	if h.issues.Configured() {
		issue, issueErr := h.issues.CreateIssue(ctx,
			fmt.Sprintf("[AIOps] %s", alarm.AlarmName),
			fmt.Sprintf("## 告警\n环境：`%s`\n\n%s\n\n%s\n\n## AI 诊断\n%s\n\n---\n*由 AI Ops Agent 自动创建，恢复后会自动关单。*", h.environment, alarm.NewStateReason, alarm.AlarmDescription, analysis),
			nil)
		if issueErr != nil {
			return fmt.Errorf("create issue for %s: %w", alarm.AlarmName, issueErr)
		}
		incident.IssueNumber, incident.IssueURL = issue.Number, issue.URL
	}
	proposal := rollback.Proposal{}
	incident.RollbackRecommended = shouldProposeRollback(analysis)
	if h.rollback != nil && incident.RollbackRecommended {
		proposal, err = h.rollback.Propose(ctx, alarm.AlarmName, incident.IssueNumber)
		if err != nil {
			log.Printf("create rollback proposal for %s failed: %v", alarm.AlarmName, err)
		}
	}
	incident.RollbackTargetSHA = proposal.TargetSHA
	if err := h.state.OpenIncident(ctx, incident); err != nil {
		return err
	}
	completed = true
	card := notify.Card{
		Title:    "🕵️ 根因分析 " + alarm.AlarmName,
		Markdown: h.analysisMarkdown(alarm.AlarmName, analysis, incident, proposal),
	}
	if incident.IssueURL != "" && incident.IssueNumber > 0 {
		card.Buttons = append(card.Buttons, notify.Button{
			Title: fmt.Sprintf("查看 GitHub 工单 #%d", incident.IssueNumber),
			URL:   incident.IssueURL,
		})
	}
	if proposal.ConfirmationURL != "" {
		card.Buttons = append(card.Buttons, notify.Button{Title: "人工确认回滚", URL: proposal.ConfirmationURL})
	}
	h.send(ctx, card)
	return nil
}

// resolve：故障恢复后回来复查，确认真没事就自动销案关单。
func (h *Handler) resolve(ctx context.Context, alarm notify.AlarmMessage) error {
	incident, err := h.state.GetIncident(ctx, alarm.AlarmName)
	if err != nil {
		return err
	}
	if incident == nil {
		// 可能是上次恢复已删事故状态、但在释放锁前中断；OK 重投时顺手清理。
		if err := h.state.Release(ctx, "incident-lock#"+alarm.AlarmName); err != nil {
			return err
		}
		return nil
	}
	state, err := h.status.AlarmState(ctx, alarm.AlarmName)
	if err != nil {
		return err
	}
	if state != "OK" {
		log.Printf("recheck %s: state is %s, keep incident open", alarm.AlarmName, state)
		return nil
	}
	if h.issues.Configured() && incident.IssueNumber > 0 {
		if err := h.issues.CloseIssue(ctx, incident.IssueNumber, "AI Ops Agent 复检确认告警已恢复，自动销案。"); err != nil {
			return fmt.Errorf("close issue #%d: %w", incident.IssueNumber, err)
		}
	}
	if err := h.state.CloseIncident(ctx, alarm.AlarmName); err != nil {
		return err
	}
	if err := h.state.Release(ctx, "incident-lock#"+alarm.AlarmName); err != nil {
		return err
	}
	h.send(ctx, notify.Card{
		Title:    "✅ 销案 " + alarm.AlarmName,
		Markdown: fmt.Sprintf("### ✅ 已销案：%s\n\n复检确认告警已恢复，相关工单已自动关闭。", alarm.AlarmName),
	})
	return nil
}

// HandlePatrol 是没出事的日子里的主动巡街（架构图：EventBridge 定时 → 趋势预测触发）。
func (h *Handler) HandlePatrol(ctx context.Context) error {
	if err := h.escalateStale(ctx); err != nil {
		return err
	}
	trend, err := h.status.ErrorTrend(ctx)
	if err != nil {
		return err
	}
	if !isClimbing(trend) {
		log.Printf("patrol: no climbing error trend %v", trend)
		return nil
	}
	// 先用便宜的启发式守门，确认有爬坡苗头才唤醒模型，控制巡检成本。
	analysis, err := h.engine.Investigate(ctx, systemPrompt, fmt.Sprintf(patrolPrompt, trend))
	if err != nil {
		return fmt.Errorf("patrol investigate: %w", err)
	}
	h.send(ctx, notify.Card{Title: "🔭 巡检预警", Markdown: "### 🔭 巡检预警：错误率正在爬坡\n\n" + analysis})
	return nil
}

// escalateStale：事故拖太久没恢复就升级警报 @所有人，只升一次。
func (h *Handler) escalateStale(ctx context.Context) error {
	incidents, err := h.state.ListOpenIncidents(ctx)
	if err != nil {
		return err
	}
	for _, incident := range incidents {
		if incident.Escalated || h.now().Sub(incident.OpenedAt) < h.escalateAfter {
			continue
		}
		if err := h.state.MarkEscalated(ctx, incident.AlarmName); err != nil {
			return err
		}
		markdown := fmt.Sprintf("### 🚨 升级警报：%s\n\n事故已持续 %d 分钟仍未恢复，请人工介入。",
			incident.AlarmName, int(h.now().Sub(incident.OpenedAt).Minutes()))
		if incident.IssueURL != "" {
			markdown += "\n\n工单：" + incident.IssueURL
		}
		h.send(ctx, notify.Card{Title: "🚨 升级警报 " + incident.AlarmName, Markdown: markdown, AtAll: true})
	}
	return nil
}

func (h *Handler) analysisMarkdown(alarmName, analysis string, incident Incident, proposal rollback.Proposal) string {
	sections := []string{"### 🕵️ 根因分析：" + alarmName, "", analysis}
	if incident.IssueURL != "" && incident.IssueNumber > 0 {
		// 钉钉客户端对 Markdown 内联链接里的 #数字 渲染不稳定；编号使用纯文本，跳转交给卡片按钮。
		sections = append(sections, "", fmt.Sprintf("工单：GitHub Issue #%d", incident.IssueNumber))
	}
	if proposal.ConfirmationURL != "" {
		shortSHA := proposal.TargetSHA
		if len(shortSHA) > 12 {
			shortSHA = shortSHA[:12]
		}
		sections = append(sections, "", fmt.Sprintf("**待确认回滚版本**：`%s`（链接 %s 失效）", shortSHA, proposal.ExpiresAt.UTC().Format("15:04 UTC")))
	}
	sections = append(sections, "", "> 本分析由 AI 自动生成；回滚等变更需人工确认后执行。")
	return strings.Join(sections, "\n")
}

func shouldProposeRollback(analysis string) bool {
	// 模型可能把结论写成同一行，也可能输出 Markdown 标题后换行再写“建议”。
	// 先去掉格式符与空白，再只读取最后一个“回滚判断”段落的开头，避免正文中的建议干扰。
	normalized := strings.Map(func(value rune) rune {
		if unicode.IsSpace(value) || strings.ContainsRune("#*_：:", value) {
			return -1
		}
		return value
	}, analysis)
	const marker = "回滚判断"
	markerIndex := strings.LastIndex(normalized, marker)
	if markerIndex < 0 {
		return false
	}
	decision := normalized[markerIndex+len(marker):]
	return strings.HasPrefix(decision, "建议")
}

// send：钉钉失败只记日志不阻塞主流程——诊断结果还在工单里，不值得为通知重试整条消息。
func (h *Handler) send(ctx context.Context, card notify.Card) {
	if !h.messenger.Configured() {
		log.Printf("dingtalk not configured, card: %s", card.Title)
		return
	}
	if err := h.messenger.Send(ctx, card); err != nil {
		log.Printf("send dingtalk card %q failed: %v", card.Title, err)
	}
}

// isClimbing：三个窗口连续上升且最后一个窗口确有错误，才算爬坡苗头。
func isClimbing(values []float64) bool {
	if len(values) < 3 {
		return false
	}
	last := values[len(values)-1]
	return last > 0 && values[len(values)-2] < last && values[len(values)-3] < values[len(values)-2]
}
