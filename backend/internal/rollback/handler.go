package rollback

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/events"
)

type ConfirmStore interface {
	Get(context.Context, string) (*Request, error)
	Claim(context.Context, string) (bool, error)
	Complete(context.Context, string) error
	Release(context.Context, string) error
}

type Dispatcher interface {
	Configured() bool
	DispatchRollback(context.Context, Request) error
}

type Handler struct {
	store      ConfirmStore
	dispatcher Dispatcher
	secret     string
	now        func() time.Time
}

func NewHandler(store ConfirmStore, dispatcher Dispatcher, secret string) *Handler {
	// 与 Planner 保持一致，避免 SecureString 尾部换行导致生成端和验签端使用不同密钥。
	return &Handler{store: store, dispatcher: dispatcher, secret: strings.TrimSpace(secret), now: time.Now}
}

func (h *Handler) Handle(ctx context.Context, request events.APIGatewayProxyRequest) (events.APIGatewayProxyResponse, error) {
	id := request.QueryStringParameters["id"]
	expires, parseErr := strconv.ParseInt(request.QueryStringParameters["expires"], 10, 64)
	signature := request.QueryStringParameters["sig"]
	if parseErr != nil || !Verify(id, expires, signature, h.secret, h.now()) {
		return htmlResponse(http.StatusForbidden, pageData{Title: "链接无效", Message: "该确认链接无效或已经过期。"}), nil
	}
	rollbackRequest, err := h.store.Get(ctx, id)
	if err != nil {
		return events.APIGatewayProxyResponse{}, err
	}
	if rollbackRequest == nil || rollbackRequest.ExpiresAt.Unix() != expires {
		return htmlResponse(http.StatusNotFound, pageData{Title: "请求不存在", Message: "找不到对应的回滚请求。"}), nil
	}

	switch request.HTTPMethod {
	case http.MethodGet:
		if rollbackRequest.Status != StatusPending {
			return htmlResponse(http.StatusConflict, pageData{Title: "请求已处理", Message: "该回滚请求已经处理，不能重复执行。"}), nil
		}
		return htmlResponse(http.StatusOK, pageData{
			Title: "确认回滚", Message: "确认后将触发 GitHub Actions，重新部署上一次成功版本。",
			AlarmName: rollbackRequest.AlarmName, Environment: rollbackRequest.Environment,
			TargetSHA: rollbackRequest.TargetSHA, ExpiresAt: rollbackRequest.ExpiresAt.Format("2006-01-02 15:04:05 UTC"),
			FormAction: fmt.Sprintf("?id=%s&expires=%d&sig=%s", id, expires, signature), CanConfirm: true,
		}), nil
	case http.MethodPost:
		if !h.dispatcher.Configured() {
			return htmlResponse(http.StatusServiceUnavailable, pageData{Title: "回滚未配置", Message: "GitHub 回滚执行器尚未配置。"}), nil
		}
		claimed, err := h.store.Claim(ctx, id)
		if err != nil {
			return events.APIGatewayProxyResponse{}, err
		}
		if !claimed {
			return htmlResponse(http.StatusConflict, pageData{Title: "请求已处理", Message: "该回滚请求已执行、正在执行或已经过期。"}), nil
		}
		if err := h.dispatcher.DispatchRollback(ctx, *rollbackRequest); err != nil {
			if releaseErr := h.store.Release(ctx, id); releaseErr != nil {
				return events.APIGatewayProxyResponse{}, fmt.Errorf("dispatch rollback: %v; release request: %w", err, releaseErr)
			}
			return events.APIGatewayProxyResponse{}, fmt.Errorf("dispatch rollback: %w", err)
		}
		if err := h.store.Complete(ctx, id); err != nil {
			return events.APIGatewayProxyResponse{}, err
		}
		return htmlResponse(http.StatusAccepted, pageData{Title: "回滚已提交", Message: "GitHub Actions 已收到请求，请在 Actions 页面查看执行与复检结果。"}), nil
	default:
		response := htmlResponse(http.StatusMethodNotAllowed, pageData{Title: "方法不允许", Message: "只支持查看和确认回滚。"})
		response.Headers["allow"] = "GET, POST"
		return response, nil
	}
}

type pageData struct {
	Title       string
	Message     string
	AlarmName   string
	Environment string
	TargetSHA   string
	ExpiresAt   string
	FormAction  string
	CanConfirm  bool
}

var pageTemplate = template.Must(template.New("rollback").Parse(`<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}} · AI Ops</title><style>
body{margin:0;min-height:100vh;display:grid;place-items:center;background:#07111b;color:#e2e8f0;font:16px system-ui,sans-serif}.card{width:min(560px,calc(100% - 40px));box-sizing:border-box;padding:32px;border:1px solid #24445c;border-radius:18px;background:#0a1926;box-shadow:0 24px 60px #0008}h1{margin-top:0;color:#5eead4}.meta{padding:16px;border-radius:10px;background:#07111b;line-height:1.8;word-break:break-all}button{width:100%;margin-top:20px;padding:13px;border:0;border-radius:9px;background:#fb7185;color:#28030b;font-weight:800;cursor:pointer}.hint{color:#94a3b8;font-size:14px}</style></head>
<body><main class="card"><h1>{{.Title}}</h1><p>{{.Message}}</p>{{if .AlarmName}}<div class="meta">告警：{{.AlarmName}}<br>环境：{{.Environment}}<br>目标版本：{{.TargetSHA}}<br>有效期：{{.ExpiresAt}}</div>{{end}}{{if .CanConfirm}}<form method="post" action="{{.FormAction}}"><button type="submit">确认回滚上一次成功版本</button></form><p class="hint">此操作只能执行一次，执行过程会写入 GitHub Actions 审计日志。</p>{{end}}</main></body></html>`))

func htmlResponse(status int, data pageData) events.APIGatewayProxyResponse {
	var body bytes.Buffer
	if err := pageTemplate.Execute(&body, data); err != nil {
		body.Reset()
		body.WriteString("页面生成失败")
		status = http.StatusInternalServerError
	}
	return events.APIGatewayProxyResponse{StatusCode: status, Headers: map[string]string{
		"content-type": "text/html; charset=utf-8", "cache-control": "no-store", "content-security-policy": "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'", "x-content-type-options": "nosniff",
	}, Body: body.String()}
}
