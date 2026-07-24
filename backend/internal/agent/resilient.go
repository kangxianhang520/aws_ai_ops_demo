package agent

import (
	"context"
	"fmt"
	"log"
)

// ResilientInvestigator keeps the incident workflow alive when Bedrock access is
// unavailable. The fallback is intentionally conservative and never recommends
// rollback because it has not run the model's evidence-gathering tool loop.
type ResilientInvestigator struct {
	primary Investigator
}

func NewResilientInvestigator(primary Investigator) *ResilientInvestigator {
	return &ResilientInvestigator{primary: primary}
}

func (r *ResilientInvestigator) Investigate(ctx context.Context, system, prompt string) (string, error) {
	analysis, err := r.primary.Investigate(ctx, system, prompt)
	if err == nil {
		return analysis, nil
	}
	log.Printf("Bedrock diagnosis unavailable, use conservative fallback: %v", err)
	return fmt.Sprintf(`**根因**
Bedrock 诊断服务当前不可用，无法完成模型工具循环；这不是业务根因结论（置信度：高）。

**证据**
原始告警已被可靠接收：%s

**建议**
1. 立即查看对应 CloudWatch 告警、Lambda 日志和最近部署记录。
2. 检查 Bedrock 账号准入、模型可用性与区域配置。

**回滚判断**：不建议`, prompt), nil
}
