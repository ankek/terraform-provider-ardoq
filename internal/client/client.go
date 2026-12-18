package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

type APIError struct {
	StatusCode int
	Message    string
	Body       string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("ardoq api error (%d): %s", e.StatusCode, e.Message)
	}
	if e.Body != "" {
		// Try to extract a human-readable message from JSON response body.
		var parsed map[string]interface{}
		if json.Unmarshal([]byte(e.Body), &parsed) == nil {
			if msg, ok := parsed["message"].(string); ok && msg != "" {
				return fmt.Sprintf("ardoq api error (%d): %s", e.StatusCode, msg)
			}
			if msg, ok := parsed["error"].(string); ok && msg != "" {
				return fmt.Sprintf("ardoq api error (%d): %s", e.StatusCode, msg)
			}
		}
		return fmt.Sprintf("ardoq api error (%d): %s", e.StatusCode, e.Body)
	}
	return fmt.Sprintf("ardoq api error (%d)", e.StatusCode)
}

// ConnectionError provides detailed diagnostics when the provider fails to connect.
type ConnectionError struct {
	BaseURL    string
	Endpoint   string
	Underlying error
}

func (e *ConnectionError) Error() string {
	var hint string
	if apiErr, ok := e.Underlying.(*APIError); ok {
		switch apiErr.StatusCode {
		case 401:
			hint = "\n\nPossible fixes:\n" +
				"  - Verify your API token is valid and not expired (tokens expire after 60 days of inactivity).\n" +
				"  - Regenerate your token at: Settings > API Tokens in the Ardoq app.\n" +
				"  - Ensure ARDOQ_API_TOKEN is set correctly (no extra whitespace or quotes)."
		case 403:
			hint = "\n\nPossible fixes:\n" +
				"  - Your token may lack permissions. Check your role in the Ardoq organization.\n" +
				"  - If your instance requires an organization label, set 'org_label' or ARDOQ_ORG_LABEL.\n" +
				"  - Ensure the User-Agent header is being sent (it is by default)."
		case 404:
			hint = fmt.Sprintf("\n\nThe URL attempted was: %s%s\n\nPossible fixes:\n"+
				"  - Verify 'base_url' does not include '/api/' — it should be just the host (e.g. https://app.ardoq.com).\n"+
				"  - If your instance has a custom domain, use that (e.g. https://yourcompany.ardoq.com).\n"+
				"  - Test manually: curl -H 'Authorization: Bearer <token>' %s/api/v2/me",
				e.BaseURL, e.Endpoint, e.BaseURL)
		case 429:
			hint = "\n\nPossible fixes:\n" +
				"  - You are being rate-limited. Wait a moment and try again.\n" +
				"  - Reduce concurrent Terraform operations against Ardoq."
		default:
			if apiErr.StatusCode >= 500 {
				hint = "\n\nPossible fixes:\n" +
					"  - The Ardoq server returned an internal error. Try again in a few minutes.\n" +
					"  - Check Ardoq status page or contact support if this persists."
			}
		}
	} else {
		hint = fmt.Sprintf("\n\nThe URL attempted was: %s%s\n\nPossible fixes:\n"+
			"  - Check your network connection and DNS resolution.\n"+
			"  - Verify 'base_url' is correct (current: %s).\n"+
			"  - If behind a proxy or firewall, ensure HTTPS traffic to Ardoq is allowed.",
			e.BaseURL, e.Endpoint, e.BaseURL)
	}

	return fmt.Sprintf("failed to connect to Ardoq API at %s%s: %s%s", e.BaseURL, e.Endpoint, e.Underlying.Error(), hint)
}

func (e *ConnectionError) Unwrap() error {
	return e.Underlying
}

type pagedResponse struct {
	Values []json.RawMessage `json:"values"`
	Meta   json.RawMessage   `json:"_meta"`
	Links  struct {
		Next struct {
			Href string `json:"href"`
		} `json:"next"`
	} `json:"_links"`
}

type Client struct {
	baseURL    *url.URL
	token      string
	orgLabel   string
	userAgent  string
	httpClient *http.Client
	retryMax   int
	timeout    time.Duration

	// VersionConflictStrategy controls the ifVersionMatch value sent on
	// updates: VersionStrategyStrict (default) or VersionStrategyLatest.
	VersionConflictStrategy string

	// OmitUserDetails removes user names and emails (UserDetailKeys) from
	// the `_meta` of every response before it is decoded.
	OmitUserDetails bool
}

const (
	VersionStrategyStrict = "strict"
	VersionStrategyLatest = "latest"
)

// IfVersionMatch returns the ifVersionMatch value to send for an update,
// given the version known from Terraform state.
func (c *Client) IfVersionMatch(stateVersion string) string {
	if c.VersionConflictStrategy == VersionStrategyLatest || stateVersion == "" {
		return IfVersionMatchLatest
	}
	return stateVersion
}

func New(baseURL, token, orgLabel, userAgent string, timeout time.Duration, retryMax int) (*Client, error) {
	if token == "" {
		return nil, errors.New("API token is empty: set token in the provider block or the ARDOQ_API_TOKEN environment variable")
	}
	if baseURL == "" {
		baseURL = "https://app.ardoq.com"
	}
	u, err := url.Parse(strings.TrimSuffix(baseURL, "/"))
	if err != nil {
		return nil, err
	}
	if userAgent == "" {
		userAgent = "terraform-provider-ardoq/dev"
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if retryMax < 0 {
		retryMax = 0
	}

	return &Client{
		baseURL:    u,
		token:      token,
		orgLabel:   orgLabel,
		userAgent:  userAgent,
		// No client-wide timeout: each attempt gets its own deadline (see
		// doWithTimeout), so large batch requests can be given more time.
		httpClient: &http.Client{},
		retryMax:   retryMax,
		timeout:    timeout,
	}, nil
}

func (c *Client) ValidateConnection(ctx context.Context) error {
	var out map[string]interface{}
	err := c.do(ctx, http.MethodGet, "/api/v2/me", nil, nil, &out)
	if err != nil {
		return &ConnectionError{
			BaseURL:    c.baseURL.String(),
			Endpoint:   "/api/v2/me",
			Underlying: err,
		}
	}
	return nil
}

func (c *Client) GetEntity(ctx context.Context, basePath, id string) (map[string]interface{}, error) {
	var out map[string]interface{}
	err := c.do(ctx, http.MethodGet, path.Join(basePath, id), nil, nil, &out)
	return out, err
}

func (c *Client) CreateEntity(ctx context.Context, basePath string, payload map[string]interface{}) (map[string]interface{}, error) {
	var out map[string]interface{}
	err := c.do(ctx, http.MethodPost, basePath, nil, payload, &out)
	return out, err
}

func (c *Client) PatchEntity(ctx context.Context, basePath, id, ifVersionMatch string, payload map[string]interface{}) (map[string]interface{}, error) {
	q := map[string]string{"ifVersionMatch": ifVersionMatch}
	var out map[string]interface{}
	err := c.do(ctx, http.MethodPatch, path.Join(basePath, id), q, payload, &out)
	return out, err
}

func (c *Client) DeleteEntity(ctx context.Context, basePath, id string) error {
	return c.do(ctx, http.MethodDelete, path.Join(basePath, id), nil, nil, nil)
}

func (c *Client) ListEntities(ctx context.Context, basePath string, query map[string]string) ([]map[string]interface{}, error) {
	raw, _, err := c.ListRaw(ctx, basePath, query)
	if err != nil {
		return nil, err
	}
	all := make([]map[string]interface{}, 0, len(raw))
	for _, r := range raw {
		var m map[string]interface{}
		if err := json.Unmarshal(r, &m); err != nil {
			return nil, err
		}
		all = append(all, m)
	}
	return all, nil
}

// ListRaw follows pagination and returns every value as raw JSON, plus the
// `_meta` object of the first page. Use it for endpoints whose values are not
// JSON objects (e.g. tabular report rows).
func (c *Client) ListRaw(ctx context.Context, basePath string, query map[string]string) ([]json.RawMessage, json.RawMessage, error) {
	all := make([]json.RawMessage, 0)
	var meta json.RawMessage
	nextPath := basePath
	nextQuery := query

	for {
		var page pagedResponse
		if err := c.do(ctx, http.MethodGet, nextPath, nextQuery, nil, &page); err != nil {
			return nil, nil, err
		}
		if meta == nil {
			meta = page.Meta
		}
		all = append(all, page.Values...)

		next := strings.TrimSpace(page.Links.Next.Href)
		if next == "" {
			break
		}

		u, err := url.Parse(next)
		if err != nil {
			return nil, nil, err
		}
		nextPath = u.Path
		nextQuery = map[string]string{}
		for k, v := range u.Query() {
			if len(v) > 0 {
				nextQuery[k] = v[0]
			}
		}
	}

	return all, meta, nil
}

// OutcomeUnknownError is returned when a request that is not safe to resend
// (a create or a batch write) failed in a way that does not tell whether the
// server applied it: a network error, a timeout or a 5xx response. Such
// requests are not retried, because a retry could apply them twice (for
// example create duplicate components).
type OutcomeUnknownError struct {
	Err error
}

func (e *OutcomeUnknownError) Error() string {
	return fmt.Sprintf("%v; the request may or may not have been applied in Ardoq, so it was not retried. "+
		"Check Ardoq for entities created by this request before running apply again", e.Err)
}

func (e *OutcomeUnknownError) Unwrap() error { return e.Err }

// retrySafe reports whether a request may be resent after an error whose
// outcome is unknown. GET, PATCH (guarded by ifVersionMatch), DELETE and the
// /batch/expand dry run are safe; POST creates and batch writes are not.
func retrySafe(method, reqPath string) bool {
	return method != http.MethodPost || reqPath == batchExpandPath
}

func (c *Client) do(ctx context.Context, method, reqPath string, query map[string]string, payload interface{}, out interface{}) error {
	return c.doWithTimeout(ctx, method, reqPath, query, payload, out, c.timeout)
}

// doWithTimeout performs a request with retries; timeout applies to each attempt.
func (c *Client) doWithTimeout(ctx context.Context, method, reqPath string, query map[string]string, payload interface{}, out interface{}, timeout time.Duration) error {
	safe := retrySafe(method, reqPath)
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}

	var lastErr error
	for attempt := 0; attempt <= c.retryMax; attempt++ {
		fullURL := *c.baseURL
		fullURL.Path = strings.TrimSuffix(c.baseURL.Path, "/") + reqPath
		q := fullURL.Query()
		for k, v := range query {
			if strings.TrimSpace(v) != "" {
				q.Set(k, v)
			}
		}
		fullURL.RawQuery = q.Encode()

		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}

		attemptCtx, cancel := context.WithTimeout(ctx, timeout)
		req, err := http.NewRequestWithContext(attemptCtx, method, fullURL.String(), reader)
		if err != nil {
			cancel()
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("User-Agent", c.userAgent)
		req.Header.Set("Accept", "application/json")
		if c.orgLabel != "" {
			req.Header.Set("X-org", c.orgLabel)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			cancel()
			if !safe {
				// Includes cancellation by the caller: the server may
				// already have committed the request.
				return &OutcomeUnknownError{Err: err}
			}
			if ctx.Err() != nil {
				return err // cancelled by the caller
			}
			lastErr = err
			if attempt < c.retryMax {
				time.Sleep(backoff(attempt))
				continue
			}
			return err
		}

		b, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		cancel()
		if readErr != nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if !safe {
				return &OutcomeUnknownError{Err: readErr}
			}
			lastErr = readErr
			if attempt < c.retryMax {
				time.Sleep(backoff(attempt))
				continue
			}
			return readErr
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if out != nil && len(b) > 0 {
				if c.OmitUserDetails {
					b = scrubUserDetails(b)
				}
				if err := json.Unmarshal(b, out); err != nil {
					if !safe {
						// The write succeeded, but its result is unreadable.
						return &OutcomeUnknownError{Err: fmt.Errorf("decoding response: %w", err)}
					}
					return err
				}
			}
			return nil
		}

		apiErr := &APIError{StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(b))}
		lastErr = apiErr

		if resp.StatusCode == http.StatusTooManyRequests && attempt < c.retryMax {
			if retryAfter := resp.Header.Get("Retry-After"); retryAfter != "" {
				if sec, err := strconv.Atoi(retryAfter); err == nil && sec > 0 {
					time.Sleep(time.Duration(sec) * time.Second)
					continue
				}
			}
			time.Sleep(backoff(attempt))
			continue
		}

		if resp.StatusCode >= 500 && !safe {
			return &OutcomeUnknownError{Err: apiErr}
		}
		if resp.StatusCode >= 500 && attempt < c.retryMax {
			time.Sleep(backoff(attempt))
			continue
		}

		return apiErr
	}

	return lastErr
}

func backoff(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	return time.Duration(1<<attempt) * 250 * time.Millisecond
}
