// Package release implements the resumable, idempotent release lifecycle used by
// the publish-release workflow.
package release

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/peterjokumsen/ci-reporting/internal/ghapi"
)

const maxAPIResponseBytes = int64(200 << 20)

func redactCredentials(value, token string) string {
	return ghapi.RedactWithToken(value, token)
}

type ErrorKind string

const (
	KindNotFound    ErrorKind = "not_found"
	KindPermission  ErrorKind = "permission"
	KindTransient   ErrorKind = "transient"
	KindRateLimited ErrorKind = "rate_limited"
	KindPermanent   ErrorKind = "permanent"
)

// APIError is a sanitized GitHub API error. It never contains request headers or
// credentials.
type APIError struct {
	Kind       ErrorKind
	StatusCode int
	Method     string
	Path       string
	Message    string
	Attempts   int
	Err        error
}

func (e *APIError) Error() string {
	var description string
	switch e.Kind {
	case KindNotFound:
		description = "resource not found"
	case KindPermission:
		description = "authentication or authorization failed"
	case KindTransient:
		description = "transient GitHub API failure"
	case KindRateLimited:
		description = "GitHub API rate limit exceeded"
	default:
		description = "GitHub API request failed"
	}
	location := strings.TrimSpace(e.Method + " " + e.Path)
	if location != "" {
		location += ": "
	}
	attempts := ""
	if e.Attempts > 1 {
		attempts = fmt.Sprintf(" (after %d attempts)", e.Attempts)
	}
	if e.StatusCode > 0 {
		message := e.Message
		if message != "" {
			message = ": " + message
		}
		return fmt.Sprintf("%s%s (HTTP %d)%s%s", location, description, e.StatusCode, message, attempts)
	}
	if e.Err != nil {
		return fmt.Sprintf("%s%s: %v%s", location, description, e.Err, attempts)
	}
	return fmt.Sprintf("%s%s%s", location, description, attempts)
}

func (e *APIError) Unwrap() error { return e.Err }

func kindOf(err error) ErrorKind {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Kind
	}
	return ""
}

func isKind(err error, kind ErrorKind) bool { return kindOf(err) == kind }

func isRetryable(err error) bool {
	kind := kindOf(err)
	return kind == KindTransient || kind == KindRateLimited
}

// Client is a minimal GitHub REST API client with explicit repository scoping,
// pagination and bounded retries for transient read failures.
type Client struct {
	BaseURL     string
	Repo        string
	Token       string
	HTTP        *http.Client
	MaxAttempts int
	Backoff     func(attempt int) time.Duration
	Sleep       func(context.Context, time.Duration) error
	Log         io.Writer
}

// NewClient creates a GitHub API client for an explicit "owner/repo" repository.
func NewClient(repo, token string) (*Client, error) {
	if err := validateRepo(repo); err != nil {
		return nil, err
	}
	return &Client{
		BaseURL:     "https://api.github.com",
		Repo:        repo,
		Token:       token,
		HTTP:        &http.Client{Timeout: 60 * time.Second},
		MaxAttempts: 3,
		Backoff:     func(attempt int) time.Duration { return time.Duration(attempt) * 500 * time.Millisecond },
		Sleep:       sleepContext,
	}, nil
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *Client) logf(format string, args ...any) {
	if c.Log == nil {
		return
	}
	fmt.Fprintf(c.Log, format+"\n", args...)
}

func (c *Client) maxAttempts() int {
	if c.MaxAttempts <= 0 {
		return 1
	}
	return c.MaxAttempts
}

func (c *Client) backoff(attempt int) time.Duration {
	if c.Backoff == nil {
		return 0
	}
	return c.Backoff(attempt)
}

type requestSpec struct {
	Method                 string
	Path                   string
	Body                   []byte
	ContentType            string
	Accept                 string
	Retry                  bool
	AllowUntrustedRedirect bool
}

func (c *Client) request(ctx context.Context, spec requestSpec) ([]byte, error) {
	attempts := 1
	if spec.Retry {
		attempts = c.maxAttempts()
	}
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		data, err := c.doOnce(ctx, spec)
		if err == nil {
			return data, nil
		}
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			apiErr.Attempts = attempt
		}
		lastErr = err
		if !spec.Retry || !isRetryable(err) || attempt == attempts {
			return nil, lastErr
		}
		delay := c.backoff(attempt)
		c.logf("Transient release API error (%s); retrying attempt %d/%d", apiErrSummary(err), attempt+1, attempts)
		if sleepErr := c.sleep(ctx, delay); sleepErr != nil {
			return nil, fmt.Errorf("waiting to retry GitHub API request: %w", sleepErr)
		}
	}
	return nil, lastErr
}

func (c *Client) sleep(ctx context.Context, delay time.Duration) error {
	if c.Sleep == nil {
		return sleepContext(ctx, delay)
	}
	return c.Sleep(ctx, delay)
}

func apiErrSummary(err error) string {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		if apiErr.StatusCode > 0 {
			return fmt.Sprintf("HTTP %d", apiErr.StatusCode)
		}
		if apiErr.Err != nil {
			return apiErr.Err.Error()
		}
	}
	return err.Error()
}

func (c *Client) doOnce(ctx context.Context, spec requestSpec) ([]byte, error) {
	fullURL, err := c.resolveURL(spec.Path)
	if err != nil {
		return nil, &APIError{Kind: KindPermanent, Method: spec.Method, Path: spec.Path, Err: err}
	}
	var body io.Reader
	if spec.Body != nil {
		body = bytes.NewReader(spec.Body)
	}
	req, err := http.NewRequestWithContext(ctx, spec.Method, fullURL, body)
	if err != nil {
		return nil, &APIError{Kind: KindPermanent, Method: spec.Method, Path: sanitizedPath(fullURL), Err: err}
	}
	accept := spec.Accept
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "ci-release-lifecycle")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if spec.ContentType != "" {
		req.Header.Set("Content-Type", spec.ContentType)
	}
	httpClient := c.httpClientForRequest(spec)
	resp, err := httpClient.Do(req)
	if err != nil {
		kind := KindTransient
		if ctx.Err() != nil {
			kind = KindPermanent
		}
		return nil, &APIError{Kind: kind, Method: spec.Method, Path: sanitizedPath(fullURL), Err: c.safeTransportError(err)}
	}
	defer resp.Body.Close()
	data, readErr := readLimited(resp.Body, maxAPIResponseBytes)
	if readErr != nil {
		return nil, &APIError{Kind: KindTransient, Method: spec.Method, Path: sanitizedPath(fullURL), StatusCode: resp.StatusCode, Err: readErr}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		kind := classifyStatus(resp)
		message := redactCredentials(extractMessage(data), c.Token)
		return nil, &APIError{
			Kind:       kind,
			StatusCode: resp.StatusCode,
			Method:     spec.Method,
			Path:       sanitizedPath(fullURL),
			Message:    message,
		}
	}
	return data, nil
}

func readLimited(reader io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		return io.ReadAll(reader)
	}
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("GitHub API response exceeds %d bytes", limit)
	}
	return data, nil
}

func (c *Client) resolveURL(raw string) (string, error) {
	parsedRaw, parseErr := url.Parse(raw)
	if parseErr == nil && parsedRaw.IsAbs() {
		if err := validateEndpointURL(parsedRaw); err != nil {
			return "", err
		}
		if !c.allowedAbsoluteHost(parsedRaw.Host) {
			return "", fmt.Errorf("refusing to send credentials to untrusted host %q", parsedRaw.Host)
		}
		return raw, nil
	}
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		return "", errors.New("GitHub API base URL is empty")
	}
	baseURL, err := url.Parse(base)
	if err != nil || baseURL.Host == "" {
		return "", fmt.Errorf("invalid GitHub API base URL %q", c.BaseURL)
	}
	if err := validateEndpointURL(baseURL); err != nil {
		return "", err
	}
	if !strings.HasPrefix(raw, "/") {
		raw = "/" + raw
	}
	return base + raw, nil
}

func validateEndpointURL(parsed *url.URL) error {
	if parsed == nil {
		return errors.New("URL is missing")
	}
	if parsed.User != nil {
		return errors.New("URL credentials are not allowed")
	}
	if parsed.Scheme == "https" {
		return nil
	}
	if parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname()) {
		return nil
	}
	return fmt.Errorf("HTTPS is required for GitHub endpoints (received scheme %q)", parsed.Scheme)
}

func isLoopbackHost(host string) bool {
	host = strings.TrimSpace(strings.ToLower(host))
	if host == "localhost" {
		return true
	}
	if parsed := net.ParseIP(strings.Trim(host, "[]")); parsed != nil {
		return parsed.IsLoopback()
	}
	return false
}

func (c *Client) httpClientForRequest(spec requestSpec) *http.Client {
	base := c.HTTP
	if base == nil {
		base = http.DefaultClient
	}
	client := *base
	basePolicy := base.CheckRedirect
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if basePolicy != nil {
			if err := basePolicy(next, via); err != nil {
				return err
			}
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if err := validateEndpointURL(next.URL); err != nil {
			return fmt.Errorf("redirect blocked: %w", err)
		}
		if c.allowedAbsoluteHost(next.URL.Host) {
			return nil
		}
		if !spec.AllowUntrustedRedirect {
			return fmt.Errorf("redirect to untrusted host %q blocked", next.URL.Host)
		}
		next.Header.Del("Authorization")
		next.Header.Del("Cookie")
		return nil
	}
	return &client
}

func (c *Client) safeTransportError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		inner := urlErr.Err
		if inner == nil {
			inner = errors.New("request failed")
		}
		return errors.New(redactCredentials(fmt.Sprintf("%s %s: %v", urlErr.Op, sanitizedPath(urlErr.URL), inner), c.Token))
	}
	return errors.New(redactCredentials(err.Error(), c.Token))
}

func (c *Client) allowedAbsoluteHost(host string) bool {
	base, err := url.Parse(strings.TrimSpace(c.BaseURL))
	if err != nil || base.Host == "" {
		return false
	}
	host = strings.ToLower(host)
	baseHost := strings.ToLower(base.Host)
	if host == baseHost {
		return true
	}
	if baseHost == "api.github.com" && host == "uploads.github.com" {
		return true
	}
	if strings.HasPrefix(baseHost, "api.") {
		return host == "uploads."+strings.TrimPrefix(baseHost, "api.")
	}
	return false
}

func sanitizedPath(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return parsed.Path
}

func classifyStatus(resp *http.Response) ErrorKind {
	switch resp.StatusCode {
	case http.StatusNotFound:
		return KindNotFound
	case http.StatusUnauthorized:
		return KindPermission
	case http.StatusForbidden:
		if isRateLimitResponse(resp) {
			return KindRateLimited
		}
		return KindPermission
	case http.StatusTooManyRequests:
		return KindRateLimited
	default:
		if resp.StatusCode >= 500 {
			return KindTransient
		}
		return KindPermanent
	}
}

func isRateLimitResponse(resp *http.Response) bool {
	if strings.TrimSpace(resp.Header.Get("Retry-After")) != "" {
		return true
	}
	return strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining")) == "0"
}

func extractMessage(data []byte) string {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return ""
	}
	var payload struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &payload) == nil && strings.TrimSpace(payload.Message) != "" {
		trimmed = strings.TrimSpace(payload.Message)
	}
	trimmed = strings.Join(strings.Fields(trimmed), " ")
	if len(trimmed) > 500 {
		trimmed = trimmed[:500] + "..."
	}
	return trimmed
}

func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	data, err := c.request(ctx, requestSpec{Method: http.MethodGet, Path: path, Retry: true})
	if err != nil {
		return err
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return &APIError{Kind: KindTransient, Method: http.MethodGet, Path: path, Err: fmt.Errorf("decoding response: %w", err)}
	}
	return nil
}

func (c *Client) sendJSON(ctx context.Context, method, path string, body, out any) error {
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding GitHub API request: %w", err)
		}
	}
	data, err := c.request(ctx, requestSpec{
		Method:      method,
		Path:        path,
		Body:        payload,
		ContentType: "application/json",
	})
	if err != nil {
		return err
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return &APIError{Kind: KindTransient, Method: method, Path: path, Err: fmt.Errorf("decoding response: %w", err)}
	}
	return nil
}

// Release is the subset of the GitHub release API used by the lifecycle.
type Release struct {
	ID              int64   `json:"id"`
	TagName         string  `json:"tag_name"`
	Name            string  `json:"name"`
	Draft           bool    `json:"draft"`
	Prerelease      bool    `json:"prerelease"`
	TargetCommitish string  `json:"target_commitish"`
	UploadURL       string  `json:"upload_url"`
	HTMLURL         string  `json:"html_url"`
	Assets          []Asset `json:"assets"`
}

// Asset is a release asset returned by the GitHub API.
type Asset struct {
	ID                 int64  `json:"id"`
	Name               string `json:"name"`
	Size               int64  `json:"size,omitempty"`
	State              string `json:"state,omitempty"`
	Digest             string `json:"digest,omitempty"`
	URL                string `json:"url,omitempty"`
	BrowserDownloadURL string `json:"browser_download_url,omitempty"`
}

type gitRef struct {
	Ref    string `json:"ref"`
	Object struct {
		SHA  string `json:"sha"`
		Type string `json:"type"`
	} `json:"object"`
}

type gitTag struct {
	SHA    string `json:"sha"`
	Object struct {
		SHA  string `json:"sha"`
		Type string `json:"type"`
	} `json:"object"`
}

type compareResult struct {
	Status     string `json:"status"`
	BaseCommit struct {
		SHA string `json:"sha"`
	} `json:"base_commit"`
	MergeBaseCommit struct {
		SHA string `json:"sha"`
	} `json:"merge_base_commit"`
}

type checkRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	App        *struct {
		Slug string `json:"slug"`
	} `json:"app"`
}

type checkRunsPage struct {
	TotalCount int        `json:"total_count"`
	CheckRuns  []checkRun `json:"check_runs"`
}

func (c *Client) GetReleaseByID(ctx context.Context, id int64) (*Release, error) {
	var release Release
	if err := c.getJSON(ctx, fmt.Sprintf("/repos/%s/releases/%d", c.Repo, id), &release); err != nil {
		return nil, err
	}
	return &release, nil
}

func (c *Client) ListReleases(ctx context.Context) ([]Release, error) {
	var all []Release
	const perPage = 100
	for page := 1; page <= 1000; page++ {
		var releases []Release
		path := fmt.Sprintf("/repos/%s/releases?per_page=%d&page=%d", c.Repo, perPage, page)
		if err := c.getJSON(ctx, path, &releases); err != nil {
			return nil, err
		}
		all = append(all, releases...)
		if len(releases) < perPage {
			return all, nil
		}
	}
	return nil, &APIError{Kind: KindPermanent, Method: http.MethodGet, Path: fmt.Sprintf("/repos/%s/releases", c.Repo), Message: "release listing exceeded pagination limit"}
}

func (c *Client) GetTagRef(ctx context.Context, tag string) (*gitRef, error) {
	var ref gitRef
	path := fmt.Sprintf("/repos/%s/git/ref/tags/%s", c.Repo, url.PathEscape(tag))
	if err := c.getJSON(ctx, path, &ref); err != nil {
		return nil, err
	}
	return &ref, nil
}

// FileExistsAtCommit reports whether path exists as a file in the repository
// tree at the exact commit SHA. Missing paths return (false, nil); all other
// API failures fail closed.
func (c *Client) FileExistsAtCommit(ctx context.Context, commitSHA, filePath string) (bool, error) {
	if !isValidSHA(commitSHA) {
		return false, fmt.Errorf("invalid commit SHA %q", commitSHA)
	}
	if strings.TrimSpace(filePath) == "" || strings.HasPrefix(filePath, "/") || strings.Contains(filePath, "\\") {
		return false, fmt.Errorf("invalid repository path %q", filePath)
	}
	segments := strings.Split(filePath, "/")
	for index, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return false, fmt.Errorf("invalid repository path %q", filePath)
		}
		segments[index] = url.PathEscape(segment)
	}
	encodedPath := strings.Join(segments, "/")
	query := url.Values{"ref": {commitSHA}}.Encode()
	var document map[string]any
	path := fmt.Sprintf("/repos/%s/contents/%s?%s", c.Repo, encodedPath, query)
	if err := c.getJSON(ctx, path, &document); err != nil {
		if isKind(err, KindNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (c *Client) GetTagObject(ctx context.Context, sha string) (*gitTag, error) {
	var tag gitTag
	path := fmt.Sprintf("/repos/%s/git/tags/%s", c.Repo, url.PathEscape(sha))
	if err := c.getJSON(ctx, path, &tag); err != nil {
		return nil, err
	}
	return &tag, nil
}

func (c *Client) Compare(ctx context.Context, base, head string) (*compareResult, error) {
	var result compareResult
	path := fmt.Sprintf("/repos/%s/compare/%s...%s", c.Repo, url.PathEscape(base), url.PathEscape(head))
	if err := c.getJSON(ctx, path, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) ListCheckRuns(ctx context.Context, sha string) ([]checkRun, error) {
	var all []checkRun
	const perPage = 100
	for page := 1; page <= 1000; page++ {
		var result checkRunsPage
		path := fmt.Sprintf("/repos/%s/commits/%s/check-runs?per_page=%d&page=%d", c.Repo, url.PathEscape(sha), perPage, page)
		if err := c.getJSON(ctx, path, &result); err != nil {
			return nil, err
		}
		all = append(all, result.CheckRuns...)
		if len(result.CheckRuns) < perPage && (result.TotalCount == 0 || len(all) >= result.TotalCount) {
			return all, nil
		}
		if len(result.CheckRuns) == 0 {
			return all, nil
		}
	}
	return nil, &APIError{Kind: KindPermanent, Method: http.MethodGet, Path: fmt.Sprintf("/repos/%s/commits/%s/check-runs", c.Repo, sha), Message: "check-run listing exceeded pagination limit"}
}

func (c *Client) DownloadAsset(ctx context.Context, id int64) ([]byte, error) {
	path := fmt.Sprintf("/repos/%s/releases/assets/%d", c.Repo, id)
	return c.request(ctx, requestSpec{
		Method:                 http.MethodGet,
		Path:                   path,
		Accept:                 "application/octet-stream",
		Retry:                  true,
		AllowUntrustedRedirect: true,
	})
}

func (c *Client) DeleteAsset(ctx context.Context, id int64) error {
	path := fmt.Sprintf("/repos/%s/releases/assets/%d", c.Repo, id)
	_, err := c.request(ctx, requestSpec{Method: http.MethodDelete, Path: path})
	return err
}

type createReleaseRequest struct {
	TagName              string `json:"tag_name"`
	TargetCommitish      string `json:"target_commitish"`
	Name                 string `json:"name"`
	Draft                bool   `json:"draft"`
	Prerelease           bool   `json:"prerelease"`
	GenerateReleaseNotes bool   `json:"generate_release_notes"`
}

func (c *Client) CreateRelease(ctx context.Context, req createReleaseRequest) (*Release, error) {
	var release Release
	path := fmt.Sprintf("/repos/%s/releases", c.Repo)
	if err := c.sendJSON(ctx, http.MethodPost, path, req, &release); err != nil {
		return nil, err
	}
	return &release, nil
}

type updateReleaseRequest struct {
	Draft      *bool `json:"draft,omitempty"`
	Prerelease *bool `json:"prerelease,omitempty"`
}

func (c *Client) UpdateRelease(ctx context.Context, id int64, draft, prerelease bool) (*Release, error) {
	body := updateReleaseRequest{Draft: &draft, Prerelease: &prerelease}
	var release Release
	path := fmt.Sprintf("/repos/%s/releases/%d", c.Repo, id)
	if err := c.sendJSON(ctx, http.MethodPatch, path, body, &release); err != nil {
		return nil, err
	}
	return &release, nil
}

func (c *Client) uploadURL(release *Release, name string) (string, error) {
	base := strings.TrimSpace(release.UploadURL)
	if base == "" {
		base = fmt.Sprintf("%s/repos/%s/releases/%d/assets", strings.TrimRight(c.BaseURL, "/"), c.Repo, release.ID)
	}
	if index := strings.Index(base, "{"); index >= 0 {
		base = base[:index]
	}
	parsed, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("invalid release upload URL: %w", err)
	}
	query := parsed.Query()
	query.Set("name", name)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func (c *Client) UploadAsset(ctx context.Context, release *Release, name string, data []byte) (*Asset, error) {
	uploadURL, err := c.uploadURL(release, name)
	if err != nil {
		return nil, err
	}
	response, err := c.request(ctx, requestSpec{
		Method:      http.MethodPost,
		Path:        uploadURL,
		Body:        data,
		ContentType: "application/octet-stream",
	})
	if err != nil {
		return nil, err
	}
	var asset Asset
	if err := json.Unmarshal(response, &asset); err != nil {
		return nil, &APIError{Kind: KindTransient, Method: http.MethodPost, Path: sanitizedPath(uploadURL), Err: fmt.Errorf("decoding uploaded asset: %w", err)}
	}
	return &asset, nil
}

func validateRepo(repo string) error {
	parts := strings.Split(repo, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return fmt.Errorf("repository must be in owner/name form (received %q)", repo)
	}
	for _, part := range parts {
		for _, char := range part {
			if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || char == '-' || char == '_' || char == '.' {
				continue
			}
			return fmt.Errorf("repository contains invalid characters: %q", repo)
		}
	}
	return nil
}
