// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package rest implements a single, dependency-free HTTP client with bounded
// retries, Retry-After handling, disabled redirects, configurable DRZ endpoints,
// and zero on-disk token caching.
package rest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Default service base URLs (overridable for DRZ regional endpoints).
const (
	DefaultApigeeEndpoint = "https://apigee.googleapis.com"
	DefaultAPIHubEndpoint = "https://apihub.googleapis.com"
	DefaultARMEndpoint    = "https://management.azure.com"

	defaultTimeout      = 60 * time.Second
	defaultMaxRetries   = 4
	defaultBaseBackoff  = 500 * time.Millisecond
	defaultMaxBackoff   = 15 * time.Second
	defaultMaxBodyBytes = 16 * 1024 * 1024 // 16 MiB
)

// TokenProvider returns a short-lived bearer token without writing it to disk.
type TokenProvider interface {
	Token(ctx context.Context) (string, error)
}

// StaticTokenProvider returns a fixed token (primarily for tests).
type StaticTokenProvider struct {
	Value string
}

// Token implements TokenProvider.
func (s StaticTokenProvider) Token(context.Context) (string, error) {
	if strings.TrimSpace(s.Value) == "" {
		return "", errors.New("empty bearer token")
	}
	return s.Value, nil
}

// GCloudTokenProvider mints an access token using gcloud ADC with fallback to
// the active gcloud CLI account. Tokens are never written to disk.
type GCloudTokenProvider struct{}

// Token implements TokenProvider.
func (GCloudTokenProvider) Token(ctx context.Context) (string, error) {
	if v := strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_ACCESS_TOKEN")); v != "" {
		return v, nil
	}
	// Prefer ADC so CLI-bound user tokens are avoided when calling REST APIs.
	if tok, err := runCommandToken(ctx, "gcloud", "auth", "application-default", "print-access-token"); err == nil && tok != "" {
		return tok, nil
	}
	tok, err := runCommandToken(ctx, "gcloud", "auth", "print-access-token")
	if err != nil {
		return "", fmt.Errorf("mint Google Cloud token via gcloud (set GOOGLE_OAUTH_ACCESS_TOKEN or run gcloud auth application-default login): %w", err)
	}
	return tok, nil
}

// AzTokenProvider mints an Azure ARM access token via Azure CLI or env var.
type AzTokenProvider struct {
	Resource string
}

// Token implements TokenProvider.
func (a AzTokenProvider) Token(ctx context.Context) (string, error) {
	if v := strings.TrimSpace(os.Getenv("AZURE_ACCESS_TOKEN")); v != "" {
		return v, nil
	}
	resource := a.Resource
	if resource == "" {
		resource = DefaultARMEndpoint
	}
	tok, err := runCommandToken(ctx, "az", "account", "get-access-token", "--resource", resource, "--query", "accessToken", "-o", "tsv")
	if err != nil {
		return "", fmt.Errorf("mint Azure token via az (set AZURE_ACCESS_TOKEN or run az login): %w", err)
	}
	return tok, nil
}

func runCommandToken(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// HTTPStatusError represents a non-2xx response with query parameters redacted.
type HTTPStatusError struct {
	Method     string
	URL        string
	StatusCode int
	Snippet    string
}

func (e *HTTPStatusError) Error() string {
	if e.Snippet != "" {
		return fmt.Sprintf("%s %s returned HTTP %d: %s", e.Method, e.URL, e.StatusCode, e.Snippet)
	}
	return fmt.Sprintf("%s %s returned HTTP %d", e.Method, e.URL, e.StatusCode)
}

// IsNotFound reports whether err is an HTTP 404 response.
func IsNotFound(err error) bool {
	var se *HTTPStatusError
	return errors.As(err, &se) && se.StatusCode == http.StatusNotFound
}

// IsForbidden reports whether err is an HTTP 403 response.
func IsForbidden(err error) bool {
	var se *HTTPStatusError
	return errors.As(err, &se) && se.StatusCode == http.StatusForbidden
}

// IsConflict reports whether err is an HTTP 409 response.
func IsConflict(err error) bool {
	var se *HTTPStatusError
	return errors.As(err, &se) && se.StatusCode == http.StatusConflict
}

// Client is a minimal HTTP client that disables redirects and retries 429/503.
type Client struct {
	HTTP         *http.Client
	Tokens       TokenProvider
	MaxRetries   int
	BaseBackoff  time.Duration
	MaxBackoff   time.Duration
	MaxBodyBytes int64
	UserAgent    string
}

// New creates a Client with redirects disabled.
func New(tokens TokenProvider) *Client {
	return &Client{
		HTTP: &http.Client{
			Timeout: defaultTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		Tokens:       tokens,
		MaxRetries:   defaultMaxRetries,
		BaseBackoff:  defaultBaseBackoff,
		MaxBackoff:   defaultMaxBackoff,
		MaxBodyBytes: defaultMaxBodyBytes,
		UserAgent:    "apim2apigee/0.1-experimental",
	}
}

// NormalizeBaseURL trims a trailing slash and validates scheme/host.
func NormalizeBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("invalid endpoint URL: %w", err)
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", fmt.Errorf("endpoint URL must include http(s) scheme and host: %q", raw)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// RedactURL strips query strings and userinfo before logging or returning errors.
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "<invalid-url>"
	}
	u.User = nil
	if u.RawQuery != "" {
		u.RawQuery = "REDACTED"
	}
	u.Fragment = ""
	return u.String()
}

// SameOrigin reports whether target shares scheme and host with base.
func SameOrigin(base, target string) bool {
	bu, err1 := url.Parse(base)
	tu, err2 := url.Parse(target)
	if err1 != nil || err2 != nil {
		return false
	}
	return strings.EqualFold(bu.Scheme, tu.Scheme) && strings.EqualFold(bu.Host, tu.Host)
}

// DoJSON sends an optional JSON payload and decodes the response into out.
func (c *Client) DoJSON(ctx context.Context, method, rawURL string, body any, out any) error {
	var payload []byte
	var err error
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request body: %w", err)
		}
	}
	respBytes, err := c.do(ctx, method, rawURL, "application/json", payload, true)
	if err != nil {
		return err
	}
	if out != nil && len(bytes.TrimSpace(respBytes)) > 0 {
		if err := json.Unmarshal(respBytes, out); err != nil {
			return fmt.Errorf("decode JSON from %s: %w", RedactURL(rawURL), err)
		}
	}
	return nil
}

// DoRaw fetches raw bytes from rawURL. Set withAuth=false for pre-signed SAS URLs.
func (c *Client) DoRaw(ctx context.Context, method, rawURL string, withAuth bool) ([]byte, error) {
	return c.do(ctx, method, rawURL, "", nil, withAuth)
}

// DoWithContentType sends an authenticated request with an explicit Content-Type
// (including empty-body requests such as POST .../keys/{key}?action=revoke with
// application/octet-stream).
func (c *Client) DoWithContentType(ctx context.Context, method, rawURL, contentType string, payload []byte) ([]byte, error) {
	return c.do(ctx, method, rawURL, contentType, payload, true)
}

// DoMultipartFile uploads a single file field as multipart/form-data.
func (c *Client) DoMultipartFile(ctx context.Context, method, rawURL, fieldName, fileName string, data []byte, out any) error {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile(fieldName, fileName)
	if err != nil {
		return fmt.Errorf("create multipart field: %w", err)
	}
	if _, err := fw.Write(data); err != nil {
		return fmt.Errorf("write multipart payload: %w", err)
	}
	if err := mw.Close(); err != nil {
		return fmt.Errorf("close multipart writer: %w", err)
	}
	respBytes, err := c.do(ctx, method, rawURL, mw.FormDataContentType(), buf.Bytes(), true)
	if err != nil {
		return err
	}
	if out != nil && len(bytes.TrimSpace(respBytes)) > 0 {
		if err := json.Unmarshal(respBytes, out); err != nil {
			return fmt.Errorf("decode JSON from %s: %w", RedactURL(rawURL), err)
		}
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, rawURL, contentType string, payload []byte, withAuth bool) ([]byte, error) {
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: defaultTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	maxBytes := c.MaxBodyBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxBodyBytes
	}

	var token string
	if withAuth && c.Tokens != nil {
		var err error
		token, err = c.Tokens.Token(ctx)
		if err != nil {
			return nil, err
		}
	}

	for attempt := 0; attempt <= c.MaxRetries; attempt++ {
		var bodyReader io.Reader
		if len(payload) > 0 {
			bodyReader = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, bodyReader)
		if err != nil {
			return nil, fmt.Errorf("build request: %w", err)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if c.UserAgent != "" {
			req.Header.Set("User-Agent", c.UserAgent)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}

		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("%s %s failed: %w", method, RedactURL(rawURL), err)
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read response from %s: %w", RedactURL(rawURL), readErr)
		}
		if int64(len(data)) > maxBytes {
			return nil, fmt.Errorf("response from %s exceeds limit of %d bytes", RedactURL(rawURL), maxBytes)
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return data, nil
		}

		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) && attempt < c.MaxRetries {
			wait := c.retryDelay(resp.Header.Get("Retry-After"), attempt)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
				continue
			}
		}

		snippet := strings.TrimSpace(string(data))
		if len(snippet) > 400 {
			snippet = snippet[:400] + "..."
		}
		return nil, &HTTPStatusError{
			Method:     method,
			URL:        RedactURL(rawURL),
			StatusCode: resp.StatusCode,
			Snippet:    snippet,
		}
	}
	return nil, fmt.Errorf("%s %s exhausted retries", method, RedactURL(rawURL))
}

func (c *Client) retryDelay(retryAfter string, attempt int) time.Duration {
	if secs, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && secs > 0 {
		d := time.Duration(secs) * time.Second
		if c.MaxBackoff > 0 && d > c.MaxBackoff {
			return c.MaxBackoff
		}
		return d
	}
	base := c.BaseBackoff
	if base <= 0 {
		base = defaultBaseBackoff
	}
	d := base << attempt
	if c.MaxBackoff > 0 && d > c.MaxBackoff {
		return c.MaxBackoff
	}
	return d
}
