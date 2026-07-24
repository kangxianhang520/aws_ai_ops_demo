package searchstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// Document is one idempotent OpenSearch bulk-index operation.
type Document struct {
	Index  string
	ID     string
	Source any
}

// Client signs OpenSearch data-plane requests with the task/Lambda IAM role.
type Client struct {
	endpoint    string
	region      string
	credentials aws.CredentialsProvider
	httpClient  *http.Client
	signer      *v4.Signer
}

// HTTPError exposes an OpenSearch response code without leaking request credentials.
type HTTPError struct {
	Method     string
	Path       string
	StatusCode int
	Body       string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("OpenSearch %s %s returned %d: %s", e.Method, e.Path, e.StatusCode, e.Body)
}

func IsHTTPStatus(err error, status int) bool {
	var responseError *HTTPError
	return errors.As(err, &responseError) && responseError.StatusCode == status
}

func New(endpoint, region string, credentials aws.CredentialsProvider) *Client {
	return &Client{
		endpoint: strings.TrimRight(endpoint, "/"), region: region, credentials: credentials,
		httpClient: &http.Client{Timeout: 25 * time.Second}, signer: v4.NewSigner(),
	}
}

func (c *Client) Bulk(ctx context.Context, documents []Document) error {
	if len(documents) == 0 {
		return nil
	}
	var payload bytes.Buffer
	encoder := json.NewEncoder(&payload)
	encoder.SetEscapeHTML(false)
	for _, document := range documents {
		if document.Index == "" || document.ID == "" {
			return fmt.Errorf("OpenSearch document index and ID are required")
		}
		if err := encoder.Encode(map[string]any{"index": map[string]string{"_index": document.Index, "_id": document.ID}}); err != nil {
			return fmt.Errorf("encode bulk metadata: %w", err)
		}
		if err := encoder.Encode(document.Source); err != nil {
			return fmt.Errorf("encode bulk document: %w", err)
		}
	}
	body, err := c.do(ctx, http.MethodPost, "/_bulk", payload.Bytes(), "application/x-ndjson")
	if err != nil {
		return err
	}
	var result struct {
		Errors bool `json:"errors"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("decode OpenSearch bulk response: %w", err)
	}
	if result.Errors {
		return fmt.Errorf("OpenSearch bulk response contains item errors: %s", truncate(body, 2_000))
	}
	return nil
}

// Search uses GET with a request body so the Agent can be granted only es:ESHttpGet.
func (c *Client) Search(ctx context.Context, indexPattern string, query map[string]any) (string, error) {
	payload, err := json.Marshal(query)
	if err != nil {
		return "", fmt.Errorf("encode OpenSearch query: %w", err)
	}
	indexPattern = strings.Trim(indexPattern, "/")
	if indexPattern == "" || strings.Contains(indexPattern, "..") {
		return "", fmt.Errorf("invalid OpenSearch index pattern")
	}
	body, err := c.do(ctx, http.MethodGet, "/"+indexPattern+"/_search?ignore_unavailable=true&allow_no_indices=true", payload, "application/json")
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func (c *Client) GetJSON(ctx context.Context, path string) ([]byte, error) {
	return c.requestJSON(ctx, http.MethodGet, path, nil)
}

func (c *Client) PutJSON(ctx context.Context, path string, value any) ([]byte, error) {
	return c.requestJSON(ctx, http.MethodPut, path, value)
}

func (c *Client) PostJSON(ctx context.Context, path string, value any) ([]byte, error) {
	return c.requestJSON(ctx, http.MethodPost, path, value)
}

func (c *Client) requestJSON(ctx context.Context, method, path string, value any) ([]byte, error) {
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "..") {
		return nil, fmt.Errorf("invalid OpenSearch API path")
	}
	var payload []byte
	var err error
	if value != nil {
		payload, err = json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("encode OpenSearch request: %w", err)
		}
	}
	return c.do(ctx, method, path, payload, "application/json")
}

func (c *Client) do(ctx context.Context, method, path string, payload []byte, contentType string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create OpenSearch request: %w", err)
	}
	request.Header.Set("Content-Type", contentType)
	credentials, err := c.credentials.Retrieve(ctx)
	if err != nil {
		return nil, fmt.Errorf("retrieve AWS credentials: %w", err)
	}
	digest := sha256.Sum256(payload)
	if err := c.signer.SignHTTP(ctx, credentials, request, hex.EncodeToString(digest[:]), "es", c.region, time.Now()); err != nil {
		return nil, fmt.Errorf("sign OpenSearch request: %w", err)
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("call OpenSearch: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("read OpenSearch response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return nil, &HTTPError{Method: method, Path: path, StatusCode: response.StatusCode, Body: truncate(body, 2_000)}
	}
	return body, nil
}

func truncate(value []byte, limit int) string {
	if len(value) <= limit {
		return string(value)
	}
	return string(value[:limit]) + "…"
}
