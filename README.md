# AWS AI Ops Demo

这是架构图的持续实现。前端使用 TypeScript、React、Vite 和 Tailwind CSS，Phaser 游戏产生可观测事件；API Gateway 将批量日志写入 SQS，Go Lambda 短时聚合并压缩到按时间分区的 S3。后端排行榜使用 Go Lambda 和 DynamoDB。告警经过 SNS/SQS 后会唤醒只读 AI Ops Agent 调查、开单、复检与升级。

## 当前范围

已实现：

- TypeScript + React + Vite + Tailwind CSS 单页应用
- React 生命周期内运行的 Phaser 2D 游戏、成绩提交与排行榜看板
- 独立 `packages/telemetry-sdk` 浏览器性能 SDK：通过 `init({ endpoint, flushIntervalMs, batchSize, maxQueueSize })` 初始化，采集 FCP/LCP/CLS/INP、导航/API 耗时、长任务、资源与运行时异常，并提供本地缓冲、批量发送和稳定 `requestId`
- `POST /telemetry`：API Gateway 直连 SQS，批处理 Go Lambda 压缩归档到 S3，失败 3 次进入死信队列
- S3 `Object Created` 事件通过 EventBridge 启动 Step Functions，再同步等待一次性 ECS Fargate 清洗任务结束
- Go 清洗容器读取遥测 GZIP、校验事件并按天写入 OpenSearch，`requestId` 作为幂等文档 ID
- 清洗容器运行失败会指数退避重试 3 次；最终失败的 S3 bucket/key 与错误进入独立运行时 DLQ，并触发 CloudWatch/SNS/钉钉告警
- `telemetry-*` 使用显式字段类型、1 个主分片和 0 个副本；ISM 自动删除创建满 7 天的可搜索索引
- `GET /analytics`：Go Lambda 使用 IAM SigV4 查询 OpenSearch，只返回事件量、会话、错误率、趋势、事件分布和 Web Vitals 聚合结果
- H5 性能日志看板：按 1 小时到 7 天时间窗口展示 ECS 清洗后的真实统计，不向浏览器暴露原始日志
- `GET /ops/status`：只读聚合 CloudWatch 当前告警、近 7 天事故、当前/上一次成功部署 SHA 和回滚建议，不向浏览器暴露 AWS、GitHub 或回滚签名凭证
- H5 运维看板：展示 AI 根因摘要、GitHub Issue 链接/状态、开单/恢复时间、最近部署版本与回滚判断
- `POST /score`、`GET /leaderboard`：Go Lambda + DynamoDB
- 排行榜响应通过 `x-aiops-function-version` 标识实际命中的 Lambda 版本，便于验证灰度流量和排障
- WAF 限流及 AWS 托管通用规则
- 私有 S3 + CloudFront 前端托管
- SAM/CloudFormation 部署、GitHub OIDC 和 PR 独立预览栈
- Lambda `live` 别名 + GitHub Actions 灰度控制器：候选版本先直调验证，再承接 10% 流量观察 5 分钟；Lambda/API 5XX 告警自动回退
- Synthetics 拨测 Canary：每 15 分钟检查前端页面、排行榜和埋点接口
- CloudWatch 告警：API 5XX、延迟异常检测（学习历史波动）、Lambda 错误、Canary 失败、DLQ 堆积
- SNS 告警主题 + SQS 队列（3 次失败进死信队列，死信堆积自身也会告警）
- 钉钉通知 Go Lambda：告警/恢复两种卡片、HMAC-SHA256 加签、密钥存 SSM
- DeepSeek / OpenAI 兼容 AI Ops Agent：只读查询 CloudWatch 指标/日志、OpenSearch 业务事件、CloudFormation 发版记录和 Synthetics 状态
- SQS 消费与 24 小时事件幂等、DynamoDB 事故状态、GitHub Issue 自动立案/恢复关单；已恢复事故保留 7 天供看板追溯
- EventBridge 每 10 分钟主动巡检错误趋势，事故 30 分钟未恢复自动升级通知
- Agent 判断近期发版需要回滚时发送钉钉 ActionCard；一次性 HMAC 链接经人工 POST 确认后触发 GitHub Actions
- 部署流水线自动记录当前/上一次成功 SHA，回滚工作流只接受记录过且属于 `main` 历史的完整提交 SHA
- CloudWatch Dashboard：API 流量/延迟、Lambda、Canary 成功率、队列深度

架构图中的核心链路均已实现。灰度只对 `main` 的共享开发环境启用；PR 预览栈和人工确认的紧急回滚使用全量发布，避免等待灰度窗口。

## 本地运行

要求 Node.js 22+、pnpm 11 和 Go 1.24+。本地开发直接运行：

```bash
cd frontend
pnpm install
pnpm dev
```

该命令会同时启动 Vite 和本地 Go API。开发环境自动通过 `/api` 代理连接 Go 服务，排行榜、成绩提交和埋点均可直接使用，不依赖 AWS。

本地看板默认返回一套完整演示数据，包括告警、开放/已恢复事故、AI 摘要、Issue、部署 SHA、回滚建议、性能趋势和排行榜，便于在没有 AWS 时验收页面。接口加 `?scenario=empty` 可检查空状态，例如：

```bash
curl 'http://127.0.0.1:8080/ops/status?scenario=empty'
```

如果希望本地前端连接已经部署的 AWS API，可在 `frontend` 目录创建 `.env.local`：

```dotenv
VITE_API_BASE_URL=https://example.execute-api.us-west-2.amazonaws.com/dev/
```

未设置该变量时，本地默认使用 Go 开发服务；生产构建仍要求通过 `VITE_API_BASE_URL` 注入 AWS API 地址。

游戏采用 9:16 竖屏模式，包含多层视差滚动、自动锁定火力、不同敌机和障碍物碰撞。

SDK 没有依赖应用内的环境变量或 React。前端只在 `src/lib/telemetry.ts` 里把运行时 API 地址传给独立包：

```ts
import { init } from "@aiops/telemetry-sdk";

const telemetry = init({
  endpoint: "https://example.execute-api.us-east-1.amazonaws.com/dev/telemetry",
  flushIntervalMs: 10_000,
  batchSize: 20,
  maxQueueSize: 500,
});
```

游戏操作：

- 手机拖动或桌面端使用 `WASD`、方向键移动
- 武器自动锁定最近敌人并持续开火
- 手机双击或桌面端按 `Shift` 冲刺，冲刺期间短暂无敌
- 连续击杀提高连击倍率，数据晶体可以得分并修复机体

## Go 后端测试

```bash
cd backend
go test ./...
```

前端 SDK 测试、类型检查和生产构建：

```bash
cd frontend
pnpm test
pnpm lint
pnpm build
```

## 部署

本地已配置 AWS 凭证和 SAM CLI 时：

```bash
sam build --template-file infrastructure/template.yaml
sam deploy --guided
```

部署完成后，把输出 `ApiBaseUrl` 写入前端构建变量，构建并同步 `frontend/dist` 到输出的 `FrontendBucketName`。

### 日志清洗镜像

为了避免第一次部署时 ECR 还是空仓库，模板参数 `CleanerEventRuleState` 默认是 `DISABLED`。GitHub Actions 会按以下顺序自动完成：部署资源、构建并推送 ARM64 清洗镜像、最后启用 S3 事件规则。事件先启动 Standard Step Functions 工作流，工作流通过 `ecs:runTask.sync` 等待容器退出；失败时按 15/30 秒指数退避共尝试 3 次，仍失败则把原始对象定位和错误写入保留 14 天的 `CleanerTaskFailureQueue`。EventBridge 无法启动工作流与容器运行失败分别使用独立 DLQ，便于区分接入故障和数据/程序故障。

本地部署时，在第一次 `sam deploy` 后执行：

```bash
REPOSITORY_URI="$(aws cloudformation describe-stacks --stack-name YOUR_STACK --query 'Stacks[0].Outputs[?OutputKey==`CleanerRepositoryUri`].OutputValue' --output text)"
RULE_NAME="$(aws cloudformation describe-stacks --stack-name YOUR_STACK --query 'Stacks[0].Outputs[?OutputKey==`CleanerEventRuleName`].OutputValue' --output text)"
aws ecr get-login-password | docker login --username AWS --password-stdin "${REPOSITORY_URI%%/*}"
docker buildx build --platform linux/arm64 -f backend/Dockerfile.cleaner -t "$REPOSITORY_URI:latest" --push backend
aws events enable-rule --name "$RULE_NAME"
```

清洗后的索引名为 `telemetry-YYYY.MM.DD`。CloudFormation 自定义资源会安装 `telemetry-v1` Index Template（显式字段类型、1 分片、0 副本）和 `telemetry-retention` ISM 策略；索引创建满 7 天后自动删除。S3 原始日志仍按独立生命周期保留，不受这条策略影响。OpenSearch 是持续计费资源，演示结束后仍应删除栈。

### 钉钉通知（可选）

栈可以在不配置钉钉的情况下部署，通知会降级为只写 CloudWatch 日志。要接通钉钉群机器人，在部署区域创建两个 SSM SecureString 参数（名称可通过模板参数 `DingTalkWebhookParameter` / `DingTalkSecretParameter` 覆盖）：

```bash
aws ssm put-parameter --name /aiops/dingtalk/webhook --type SecureString --value 'https://oapi.dingtalk.com/robot/send?access_token=xxx'
```

```bash
aws ssm put-parameter --name /aiops/dingtalk/secret --type SecureString --value 'SECxxxxxxxx'
```

机器人安全设置选择"加签"，secret 即加签密钥。参数修改后 Lambda 冷启动时生效，无需重新部署。

### AI Ops Agent（可选集成）

Agent 使用 OpenAI Chat Completions 兼容接口，默认连接 DeepSeek：

- `LLMBaseURL=https://api.deepseek.com`
- `LLMModel=deepseek-v4-flash`
- `LLMApiKeyParameter=/aiops/llm/api-key`

API Key 只存入 SSM SecureString，不写入模板、Lambda 环境变量或 GitHub：

```bash
aws ssm put-parameter --name /aiops/llm/api-key --type SecureString --value 'sk-xxx' --overwrite
```

适配器保留 `Investigate(ctx, system, prompt)` 接口和只读工具循环。要切换其他 OpenAI 兼容服务，只需在部署时覆盖 `LLMBaseURL` 与 `LLMModel`；Base URL 可以是类似 `https://provider.example/v1` 的地址，Agent 会自动追加 `/chat/completions`。API 不可用、Key 未配置或余额不足时，Agent 会发送明确标注的保守规则诊断并禁止建议回滚，避免告警反复进入死信队列。

GitHub 自动工单和人工确认回滚需要把 fine-grained token 放进 SSM SecureString。Token 需要目标仓库的 Issues、Actions 读写权限：

```bash
aws ssm put-parameter --name /aiops/github/token --type SecureString --value 'github_pat_xxx'
```

一次性确认链接还需要独立签名密钥：

```bash
aws ssm put-parameter --name /aiops/rollback/signing-secret --type SecureString --value "$(openssl rand -hex 32)"
```

再通过模板参数 `GitHubRepository=owner/repo` 启用。CI 会自动使用当前 `${{ github.repository }}`；SSM 参数不存在时 Agent 会安全降级为只做诊断和通知，不创建工单。

Agent 的 AWS IAM 权限只允许读取指标、Lambda/OpenSearch 日志、部署记录和 Canary 状态；它没有部署、回滚或修改业务资源的权限。

每次完整部署成功后，工作流会维护：

- `/aiops/<environment>/deploy/last-good-sha`
- `/aiops/<environment>/deploy/previous-good-sha`

至少需要两个不同提交成功部署后，Agent 才有“上一次成功版本”可供回滚。根因分析明确输出“回滚判断：建议”时，钉钉卡片才会出现确认按钮。确认链接默认 15 分钟过期，GET 只显示目标版本，POST 才触发 `.github/workflows/rollback.yml`，并且 DynamoDB 条件写保证只能执行一次。

建议在 GitHub 仓库创建名为 `rollback` 的 Environment，并配置 required reviewers。这样钉钉确认后，GitHub 仍会在真正取得 OIDC 部署权限前保留最后一道审批。

GitHub Actions 需要设置两个 repository variables：

- `AWS_DEPLOY_ROLE_ARN`：允许 GitHub OIDC 承担的部署角色
- `AWS_REGION`：部署区域，未设置时使用 `us-east-1`

`AWS_DEPLOY_ROLE_ARN` 对应的 IAM 角色还需要对 `/aiops/*/deploy/*` 参数具备 `ssm:GetParameter` 和 `ssm:PutParameter` 权限，用于维护成功版本指针。生产环境建议把资源 ARN 收紧到实际区域、账号和环境。

### 10% 灰度与自动回退

当前 AWS 账号未开通 CodeDeploy，因此排行榜 Lambda 使用 GitHub Actions 直接管理 `live` 别名和版本权重，避免引入受限服务。正式部署按以下顺序执行：

1. 发布候选 Lambda 不可变版本，并直接调用该版本验证 `GET /leaderboard` 返回 200。
2. 验证通过后，`live` 别名将 10% 流量分配给候选版本并观察 5 分钟；若函数代码和配置未变化、候选版本与 `live` 相同，则安全跳过无意义的流量切换。
3. `leaderboard-live-errors` 或 `canary-api-5xx` 任一告警进入 ALARM，工作流的退出陷阱立即恢复旧版本权重。
4. 观察窗口无异常后，流量自动提升到 100%，CloudFormation 部署才算完成。

模板参数 `UseLeaderboardAlias` 控制 API Gateway 是否调用 `live` 别名。共享开发环境使用别名，PR 预览和紧急回滚直接调用函数。首次迁移只建立稳定别名，后续每次 `main` 部署执行完整 10% 灰度。这是无需 AI 参与的确定性保命链路；AI Ops Agent 的回滚建议仍需钉钉人工确认。

推送 `main` 部署开发环境；PR 创建或更新时部署 `pr-N` 栈，PR 关闭后清空并删除对应资源。

## 数据契约

埋点批次格式：

```json
{
  "schemaVersion": 1,
  "events": [
    {
      "requestId": "uuid",
      "sessionId": "uuid",
      "type": "game_started",
      "occurredAt": "2026-07-22T00:00:00.000Z",
      "page": "/",
      "attributes": {}
    }
  ]
}
```

服务端后续清洗与幂等处理应以 `requestId` 为唯一事件标识。
