package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// AlarmMessage 是 CloudWatch 告警经 SNS 投递的消息体。
type AlarmMessage struct {
	AlarmName        string `json:"AlarmName"`
	AlarmDescription string `json:"AlarmDescription"`
	NewStateValue    string `json:"NewStateValue"`
	OldStateValue    string `json:"OldStateValue"`
	NewStateReason   string `json:"NewStateReason"`
	StateChangeTime  string `json:"StateChangeTime"`
	Region           string `json:"Region"`
	Trigger          struct {
		MetricName string `json:"MetricName"`
		Namespace  string `json:"Namespace"`
	} `json:"Trigger"`
}

func ParseAlarm(raw string) (AlarmMessage, error) {
	var alarm AlarmMessage
	if err := json.Unmarshal([]byte(raw), &alarm); err != nil {
		return AlarmMessage{}, fmt.Errorf("parse alarm message: %w", err)
	}
	if alarm.AlarmName == "" {
		return AlarmMessage{}, fmt.Errorf("alarm message missing AlarmName")
	}
	return alarm, nil
}

// Card 是发往钉钉的 markdown 卡片。告警和恢复是两种不同的消息，恢复通知不应吓人。
// AtAll 仅用于升级警报（拖太久没恢复时 @所有人）。
type Card struct {
	Title    string
	Markdown string
	AtAll    bool
	Buttons  []Button
}

type Button struct {
	Title string
	URL   string
}

func BuildCard(alarm AlarmMessage) Card {
	badge, headline := "⚪ 状态未知", "监控状态变化"
	switch alarm.NewStateValue {
	case "ALARM":
		badge, headline = "🔴 故障告警", "出事了，需要关注"
	case "OK":
		badge, headline = "🟢 恢复通知", "已恢复，无需操作"
	case "INSUFFICIENT_DATA":
		badge, headline = "⚪ 数据不足", "指标暂时无数据"
	}
	description := alarm.AlarmDescription
	if description == "" {
		description = alarm.Trigger.Namespace + " / " + alarm.Trigger.MetricName
	}
	lines := []string{
		"### " + badge + "：" + alarm.AlarmName,
		"",
		"**结论**：" + headline,
		"",
		"**说明**：" + description,
		"",
		"**原因**：" + alarm.NewStateReason,
		"",
		"**时间**：" + alarm.StateChangeTime + "（" + alarm.Region + "）",
	}
	return Card{Title: badge + " " + alarm.AlarmName, Markdown: strings.Join(lines, "\n")}
}

// Sign 生成钉钉机器人加签参数：HMAC-SHA256(timestamp + "\n" + secret)。
func Sign(timestampMs int64, secret string) string {
	payload := strconv.FormatInt(timestampMs, 10) + "\n" + secret
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

type Client struct {
	webhook    string
	secret     string
	httpClient *http.Client
	now        func() time.Time
}

func NewClient(webhook, secret string) *Client {
	return &Client{webhook: webhook, secret: secret, httpClient: &http.Client{Timeout: 8 * time.Second}, now: time.Now}
}

// Configured 表示 webhook 已就绪；未配置时调用方应降级为日志模式而不是报错。
func (c *Client) Configured() bool {
	return c.webhook != ""
}

func (c *Client) Send(ctx context.Context, card Card) error {
	endpoint, err := c.signedURL()
	if err != nil {
		return err
	}
	payload := map[string]any{
		"msgtype":  "markdown",
		"markdown": map[string]string{"title": card.Title, "text": card.Markdown},
		"at":       map[string]any{"isAtAll": card.AtAll},
	}
	if len(card.Buttons) > 0 {
		buttons := make([]map[string]string, 0, len(card.Buttons))
		for _, button := range card.Buttons {
			if button.Title == "" || button.URL == "" {
				continue
			}
			buttons = append(buttons, map[string]string{"title": button.Title, "actionURL": button.URL})
		}
		if len(buttons) > 0 {
			payload = map[string]any{
				"msgtype": "actionCard",
				"actionCard": map[string]any{
					"title": card.Title, "text": card.Markdown, "btnOrientation": "0", "btns": buttons,
				},
			}
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode dingtalk payload: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build dingtalk request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("call dingtalk webhook: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	var result struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return fmt.Errorf("decode dingtalk response: %w", err)
	}
	if response.StatusCode != http.StatusOK || result.ErrCode != 0 {
		return fmt.Errorf("dingtalk rejected message: http=%d errcode=%d errmsg=%s", response.StatusCode, result.ErrCode, result.ErrMsg)
	}
	return nil
}

func (c *Client) signedURL() (string, error) {
	parsed, err := url.Parse(c.webhook)
	if err != nil {
		return "", fmt.Errorf("invalid webhook url: %w", err)
	}
	if c.secret != "" {
		timestamp := c.now().UnixMilli()
		query := parsed.Query()
		query.Set("timestamp", strconv.FormatInt(timestamp, 10))
		query.Set("sign", Sign(timestamp, c.secret))
		parsed.RawQuery = query.Encode()
	}
	return parsed.String(), nil
}
