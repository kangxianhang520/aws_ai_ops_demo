package rollback

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

type RequestStore interface {
	Create(context.Context, Request) error
}

type ParameterReader interface {
	Get(context.Context, string) (string, error)
}

type PlannerConfig struct {
	Environment            string
	ConfirmationBaseURL    string
	PreviousSHAParameter   string
	SigningSecretParameter string
	TTL                    time.Duration
}

type Proposal struct {
	ConfirmationURL string
	TargetSHA       string
	ExpiresAt       time.Time
}

type Planner struct {
	store  RequestStore
	params ParameterReader
	config PlannerConfig
	now    func() time.Time
}

func NewPlanner(store RequestStore, params ParameterReader, config PlannerConfig) *Planner {
	if config.TTL == 0 {
		config.TTL = 15 * time.Minute
	}
	return &Planner{store: store, params: params, config: config, now: time.Now}
}

func (p *Planner) Propose(ctx context.Context, alarmName string, issueNumber int) (Proposal, error) {
	if p.config.ConfirmationBaseURL == "" || p.config.PreviousSHAParameter == "" || p.config.SigningSecretParameter == "" {
		return Proposal{}, nil
	}
	targetSHA, err := p.params.Get(ctx, p.config.PreviousSHAParameter)
	if err != nil {
		return Proposal{}, fmt.Errorf("read previous successful SHA: %w", err)
	}
	secret, err := p.params.Get(ctx, p.config.SigningSecretParameter)
	if err != nil {
		return Proposal{}, fmt.Errorf("read rollback signing secret: %w", err)
	}
	targetSHA, secret = strings.TrimSpace(targetSHA), strings.TrimSpace(secret)
	if targetSHA == "" || secret == "" {
		return Proposal{}, nil
	}
	if !shaPattern.MatchString(targetSHA) {
		return Proposal{}, fmt.Errorf("previous successful SHA is invalid")
	}
	id, err := randomID()
	if err != nil {
		return Proposal{}, err
	}
	now := p.now().UTC()
	expires := now.Add(p.config.TTL)
	request := Request{ID: id, AlarmName: alarmName, TargetSHA: targetSHA, Environment: p.config.Environment, IssueNumber: issueNumber, CreatedAt: now, ExpiresAt: expires}
	if err := p.store.Create(ctx, request); err != nil {
		return Proposal{}, err
	}
	confirmationURL, err := buildConfirmationURL(p.config.ConfirmationBaseURL, id, expires.Unix(), secret)
	if err != nil {
		return Proposal{}, err
	}
	return Proposal{ConfirmationURL: confirmationURL, TargetSHA: targetSHA, ExpiresAt: expires}, nil
}

func buildConfirmationURL(baseURL, id string, expires int64, secret string) (string, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return "", fmt.Errorf("parse confirmation URL: %w", err)
	}
	query := parsed.Query()
	query.Set("id", id)
	query.Set("expires", strconv.FormatInt(expires, 10))
	query.Set("sig", Sign(id, expires, secret))
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func Sign(id string, expires int64, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(id + "." + strconv.FormatInt(expires, 10)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func Verify(id string, expires int64, signature, secret string, now time.Time) bool {
	if id == "" || signature == "" || secret == "" || expires < now.Unix() {
		return false
	}
	expected := Sign(id, expires, secret)
	return hmac.Equal([]byte(expected), []byte(signature))
}

func randomID() (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate rollback request ID: %w", err)
	}
	return hex.EncodeToString(buffer), nil
}
