package sonarlocal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrAuthentication classifies rejected developer credentials without
// exposing credential values.
var ErrAuthentication = errors.New("sonar authentication failed")

// HTTPOptions configures the bounded read-only SonarCloud API client.
type HTTPOptions struct {
	BaseURL        string
	Token          string
	Client         *http.Client
	MaxAttempts    int
	BaseDelay      time.Duration
	MaxDelay       time.Duration
	RequestTimeout time.Duration
	MaxPages       int
	PageSize       int
	Sleep          func(context.Context, time.Duration) error
}

// HTTPClient implements bounded read-only SonarCloud API access.
type HTTPClient struct {
	baseURL        string
	approvedOrigin *url.URL
	token          string
	client         *http.Client
	maxAttempts    int
	baseDelay      time.Duration
	maxDelay       time.Duration
	requestTimeout time.Duration
	maxPages       int
	pageSize       int
	sleep          func(context.Context, time.Duration) error
}

// NewHTTPClient validates options and builds a bounded GET-only client.
func NewHTTPClient(options HTTPOptions) (*HTTPClient, error) {
	parsed, err := parseAPIBaseURL(options.BaseURL)
	if err != nil {
		return nil, err
	}
	approvedOrigin := &url.URL{Scheme: parsed.Scheme, Host: parsed.Host}
	return &HTTPClient{
		baseURL:        strings.TrimRight(parsed.String(), "/"),
		approvedOrigin: approvedOrigin,
		token:          strings.TrimSpace(options.Token),
		client:         newBoundedRedirectClient(options.Client, approvedOrigin),
		maxAttempts:    boundedAttempts(options.MaxAttempts),
		baseDelay:      durationOrDefault(options.BaseDelay, 150*time.Millisecond),
		maxDelay:       durationOrDefault(options.MaxDelay, 2*time.Second),
		requestTimeout: durationOrDefault(options.RequestTimeout, 15*time.Second),
		maxPages:       boundedPages(options.MaxPages),
		pageSize:       boundedPageSize(options.PageSize),
		sleep:          requestSleep(options.Sleep),
	}, nil
}

func parseAPIBaseURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return nil, fmt.Errorf("invalid Sonar API base URL")
	}
	return parsed, nil
}

func newBoundedRedirectClient(base *http.Client, approvedOrigin *url.URL) *http.Client {
	client := &http.Client{}
	if base != nil {
		copied := *base
		client = &copied
	}
	previousRedirect := client.CheckRedirect
	client.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many Sonar API redirects")
		}
		if !sameAPIOrigin(approvedOrigin, request.URL) {
			return fmt.Errorf("refusing Sonar API redirect from approved host %s to %s", approvedOrigin.Host, request.URL.Host)
		}
		if previousRedirect != nil {
			return previousRedirect(request, via)
		}
		return nil
	}
	return client
}

func requestSleep(sleep func(context.Context, time.Duration) error) func(context.Context, time.Duration) error {
	if sleep == nil {
		return sleepContext
	}
	return sleep
}

func boundedAttempts(value int) int {
	if value <= 0 {
		return 3
	}
	if value > 5 {
		return 5
	}
	return value
}

func durationOrDefault(value, fallback time.Duration) time.Duration {
	if value <= 0 {
		return fallback
	}
	return value
}

func boundedPages(value int) int {
	if value <= 0 {
		return 20
	}
	return value
}

func boundedPageSize(value int) int {
	if value <= 0 {
		return 100
	}
	if value > 500 {
		return 500
	}
	return value
}

func sameAPIOrigin(approved, candidate *url.URL) bool {
	if approved == nil || candidate == nil {
		return false
	}
	return strings.EqualFold(approved.Scheme, candidate.Scheme) && strings.EqualFold(approved.Host, candidate.Host)
}

func (c *HTTPClient) getJSON(ctx context.Context, path string, query url.Values, output any) error {
	endpoint := c.baseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	var lastErr error
	for attempt := 1; attempt <= c.maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		response, retryable, requestErr := c.executeRequest(ctx, endpoint)
		if requestErr != nil {
			if !retryable {
				return requestErr
			}
			lastErr = requestErr
		} else {
			retry, responseErr := c.handleResponse(path, response, output)
			if responseErr == nil {
				return nil
			}
			if !retry {
				return responseErr
			}
			lastErr = responseErr
		}
		if attempt < c.maxAttempts {
			if sleepErr := c.sleep(ctx, c.retryDelay(attempt)); sleepErr != nil {
				return sleepErr
			}
		}
	}
	if lastErr != nil {
		return lastErr
	}
	return errors.New("Sonar API request failed")
}

type apiResponse struct {
	statusCode int
	body       []byte
}

func (c *HTTPClient) executeRequest(ctx context.Context, endpoint string) (apiResponse, bool, error) {
	requestCtx, cancel := context.WithTimeout(ctx, c.requestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return apiResponse{}, false, fmt.Errorf("create Sonar API request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	if c.token != "" {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}
	response, err := c.client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return apiResponse{}, false, ctx.Err()
		}
		return apiResponse{}, false, fmt.Errorf("Sonar API request failed: %w", err)
	}
	if response.Request != nil && response.Request.URL != nil && !sameAPIOrigin(c.approvedOrigin, response.Request.URL) {
		_ = response.Body.Close()
		return apiResponse{}, false, fmt.Errorf("Sonar API response left approved host %s", c.approvedOrigin.Host)
	}
	body, readErr := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	closeErr := response.Body.Close()
	if readErr != nil {
		return apiResponse{}, false, fmt.Errorf("read Sonar API response: %w", readErr)
	}
	if closeErr != nil {
		return apiResponse{}, false, fmt.Errorf("close Sonar API response: %w", closeErr)
	}
	return apiResponse{statusCode: response.StatusCode, body: body}, false, nil
}

func (c *HTTPClient) handleResponse(path string, response apiResponse, output any) (bool, error) {
	if response.statusCode >= 200 && response.statusCode < 300 {
		if err := json.Unmarshal(response.body, output); err != nil {
			return false, fmt.Errorf("decode Sonar API response from %s: %w", path, err)
		}
		return false, nil
	}
	message := RedactSecrets(sonarErrorMessage(response.body, response.statusCode), c.token)
	if response.statusCode == http.StatusUnauthorized || response.statusCode == http.StatusForbidden {
		return false, fmt.Errorf("%w: %s", ErrAuthentication, message)
	}
	pathError := fmt.Errorf("Sonar API %s: %s", path, message)
	if response.statusCode == http.StatusTooManyRequests || response.statusCode >= 500 {
		return true, pathError
	}
	return false, pathError
}

func (c *HTTPClient) retryDelay(attempt int) time.Duration {
	delay := c.baseDelay
	for step := 1; step < attempt; step++ {
		delay *= 2
		if delay >= c.maxDelay {
			return c.maxDelay
		}
	}
	if delay > c.maxDelay {
		return c.maxDelay
	}
	return delay
}

func sonarErrorMessage(body []byte, status int) string {
	var document struct {
		Errors []struct {
			Msg string `json:"msg"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &document); err == nil && len(document.Errors) > 0 {
		messages := make([]string, 0, len(document.Errors))
		for _, item := range document.Errors {
			if strings.TrimSpace(item.Msg) != "" {
				messages = append(messages, strings.TrimSpace(item.Msg))
			}
		}
		if len(messages) > 0 {
			return fmt.Sprintf("HTTP %d: %s", status, strings.Join(messages, "; "))
		}
	}
	return fmt.Sprintf("HTTP %d", status)
}

func (c *HTTPClient) CheckOrganization(ctx context.Context, organization string) (OrganizationCapability, error) {
	var document struct {
		Organization struct {
			Key          string `json:"key"`
			Subscription string `json:"subscription"`
		} `json:"organization"`
	}
	query := url.Values{"organization": {organization}}
	if err := c.getJSON(ctx, "/api/navigation/organization", query, &document); err != nil {
		return OrganizationCapability{}, err
	}
	if strings.TrimSpace(document.Organization.Subscription) == "" {
		return OrganizationCapability{}, errors.New("Sonar organization response is missing subscription capability")
	}
	if document.Organization.Key != "" && document.Organization.Key != organization {
		return OrganizationCapability{}, fmt.Errorf("Sonar organization response %q does not match %q", document.Organization.Key, organization)
	}
	return OrganizationCapability{Subscription: document.Organization.Subscription}, nil
}

func (c *HTTPClient) CheckProject(ctx context.Context, organization, projectKey string) (ProjectCapability, error) {
	var document struct {
		Component struct {
			Key          string `json:"key"`
			Organization string `json:"organization"`
			Qualifier    string `json:"qualifier"`
			Visibility   string `json:"visibility"`
		} `json:"component"`
	}
	query := url.Values{"component": {projectKey}, "organization": {organization}}
	if err := c.getJSON(ctx, "/api/components/show", query, &document); err != nil {
		return ProjectCapability{}, err
	}
	if document.Component.Key == "" {
		return ProjectCapability{}, errors.New("Sonar project response is missing component identity")
	}
	visibility := NormalizeVisibility(document.Component.Visibility)
	if visibility == CapabilityUnknown {
		return ProjectCapability{}, errors.New("Sonar project response is missing or has invalid visibility")
	}
	return ProjectCapability{
		Key:          document.Component.Key,
		Organization: document.Component.Organization,
		Qualifier:    document.Component.Qualifier,
		Visibility:   visibility,
	}, nil
}

const automaticAnalysisSettingKey = "sonar.autoscan.enabled"

func (c *HTTPClient) CheckAnalysisMode(ctx context.Context, _, projectKey string) (AnalysisModeEvidence, error) {
	var document struct {
		Settings *[]struct {
			Key    string   `json:"key"`
			Value  string   `json:"value"`
			Values []string `json:"values"`
		} `json:"settings"`
	}
	query := url.Values{
		"component": {projectKey},
		"keys":      {automaticAnalysisSettingKey},
	}
	if err := c.getJSON(ctx, "/api/settings/values", query, &document); err != nil {
		return AnalysisModeEvidence{}, err
	}
	if document.Settings == nil {
		return AnalysisModeEvidence{}, errors.New("Sonar settings response is missing settings list")
	}
	found := false
	rawValue := ""
	for _, setting := range *document.Settings {
		if setting.Key != automaticAnalysisSettingKey {
			continue
		}
		if found {
			return AnalysisModeEvidence{}, errors.New("Sonar settings response contains duplicate automatic-analysis setting")
		}
		found = true
		rawValue = strings.TrimSpace(setting.Value)
		if rawValue == "" && len(setting.Values) > 1 {
			return AnalysisModeEvidence{}, errors.New("Sonar automatic-analysis setting has multiple values")
		}
		if rawValue == "" && len(setting.Values) == 1 {
			rawValue = strings.TrimSpace(setting.Values[0])
		}
	}
	if !found {
		return AnalysisModeEvidence{Mode: CapabilityUnknown, SettingPresent: false}, nil
	}
	switch strings.ToLower(rawValue) {
	case "false":
		return AnalysisModeEvidence{Mode: AnalysisModeCI, SettingPresent: true}, nil
	case "true":
		return AnalysisModeEvidence{Mode: AnalysisModeAutomatic, SettingPresent: true}, nil
	default:
		return AnalysisModeEvidence{Mode: CapabilityUnknown, SettingPresent: true}, nil
	}
}

func (c *HTTPClient) ListBranches(ctx context.Context, organization, projectKey string) ([]BranchSummary, error) {
	var document struct {
		Branches *[]struct {
			Name   string `json:"name"`
			IsMain bool   `json:"isMain"`
		} `json:"branches"`
	}
	query := url.Values{"project": {projectKey}, "organization": {organization}}
	if err := c.getJSON(ctx, "/api/project_branches/list", query, &document); err != nil {
		return nil, err
	}
	if document.Branches == nil {
		return nil, errors.New("Sonar project branches response is missing branches list")
	}
	branches := make([]BranchSummary, 0, len(*document.Branches))
	for _, branch := range *document.Branches {
		branches = append(branches, BranchSummary{Name: branch.Name, IsMain: branch.IsMain})
	}
	if err := ValidateBranchList(branches); err != nil {
		return nil, err
	}
	return branches, nil
}

// ValidateBranchList fails closed on missing, duplicate or malformed branch
// metadata so target collision checks cannot silently pass.
func ValidateBranchList(branches []BranchSummary) error {
	if len(branches) == 0 {
		return errors.New("Sonar project branches list is empty or missing")
	}
	seen := make(map[string]bool, len(branches))
	mainCount := 0
	for _, branch := range branches {
		name := strings.TrimSpace(branch.Name)
		if name == "" || name != branch.Name || strings.ContainsAny(name, whitespaceChars) {
			return fmt.Errorf("Sonar project branches list contains invalid branch name %q", branch.Name)
		}
		if seen[name] {
			return fmt.Errorf("Sonar project branches list contains duplicate branch %q", name)
		}
		seen[name] = true
		if branch.IsMain {
			mainCount++
		}
	}
	if mainCount != 1 {
		return fmt.Errorf("Sonar project branches list must contain exactly one main branch, got %d", mainCount)
	}
	return nil
}

func (c *HTTPClient) GetTask(ctx context.Context, taskID string) (TaskStatus, error) {
	var document struct {
		Task struct {
			ID           string `json:"id"`
			Status       string `json:"status"`
			AnalysisID   string `json:"analysisId"`
			ComponentKey string `json:"componentKey"`
			ErrorMessage string `json:"errorMessage"`
		} `json:"task"`
	}
	query := url.Values{"id": {taskID}}
	if err := c.getJSON(ctx, "/api/ce/task", query, &document); err != nil {
		return TaskStatus{}, err
	}
	if document.Task.ID == "" && document.Task.Status == "" {
		return TaskStatus{}, errors.New("Sonar Compute Engine task response is empty")
	}
	return TaskStatus{
		ID:           document.Task.ID,
		Status:       document.Task.Status,
		AnalysisID:   document.Task.AnalysisID,
		ComponentKey: document.Task.ComponentKey,
		ErrorMessage: document.Task.ErrorMessage,
	}, nil
}

type pagingInfo struct {
	PageIndex int `json:"pageIndex"`
	PageSize  int `json:"pageSize"`
	Total     int `json:"total"`
}

func (c *HTTPClient) paginate(
	ctx context.Context,
	path string,
	baseQuery url.Values,
	fetch func(ctx context.Context, query url.Values) (pageCount int, paging pagingInfo, err error),
) (int, error) {
	expectedTotal := -1
	accumulated := 0
	for page := 1; page <= c.maxPages; page++ {
		query := paginationQuery(baseQuery, page, c.pageSize)
		pageCount, paging, err := fetch(ctx, query)
		if err != nil {
			return accumulated, err
		}
		if err := validatePage(path, page, expectedTotal, paging, pageCount, c.pageSize); err != nil {
			return accumulated, err
		}
		if expectedTotal < 0 {
			expectedTotal = paging.Total
			if expectedTotal > c.maxPages*c.pageSize {
				return accumulated, fmt.Errorf("Sonar API %s requires more than %d pages", path, c.maxPages)
			}
		}
		accumulated += pageCount
		if accumulated > expectedTotal {
			return accumulated, fmt.Errorf("Sonar API %s returned more items than total %d", path, expectedTotal)
		}
		if accumulated == expectedTotal {
			return accumulated, nil
		}
		if pageCount == 0 {
			return accumulated, fmt.Errorf("Sonar API %s returned an empty page before total %d", path, expectedTotal)
		}
	}
	return accumulated, fmt.Errorf("Sonar API %s exceeded %d pages", path, c.maxPages)
}

func paginationQuery(baseQuery url.Values, page, pageSize int) url.Values {
	query := url.Values{}
	for key, values := range baseQuery {
		for _, value := range values {
			query.Add(key, value)
		}
	}
	query.Set("ps", strconv.Itoa(pageSize))
	query.Set("p", strconv.Itoa(page))
	return query
}

func validatePage(path string, page, expectedTotal int, paging pagingInfo, pageCount, requestedPageSize int) error {
	if paging.PageIndex != page {
		return fmt.Errorf("Sonar API %s returned page %d while requesting page %d", path, paging.PageIndex, page)
	}
	if paging.PageSize <= 0 || paging.PageSize > 500 || paging.Total < 0 {
		return fmt.Errorf("Sonar API %s returned invalid paging metadata", path)
	}
	if paging.PageSize != requestedPageSize {
		return fmt.Errorf("Sonar API %s returned page size %d while requesting %d", path, paging.PageSize, requestedPageSize)
	}
	if expectedTotal >= 0 && paging.Total != expectedTotal {
		return fmt.Errorf("Sonar API %s changed total count between pages", path)
	}
	if pageCount < 0 {
		return fmt.Errorf("Sonar API %s returned negative item count", path)
	}
	remaining := paging.Total - (page-1)*paging.PageSize
	expectedCount := paging.PageSize
	if remaining < expectedCount {
		expectedCount = remaining
	}
	if expectedCount < 0 {
		expectedCount = 0
	}
	if pageCount != expectedCount {
		return fmt.Errorf("Sonar API %s returned %d items on page %d, want %d", path, pageCount, page, expectedCount)
	}
	return nil
}

func (c *HTTPClient) SearchAnalyses(ctx context.Context, organization, projectKey, branch string) ([]AnalysisSummary, error) {
	var all []AnalysisSummary
	baseQuery := url.Values{
		"project":      {projectKey},
		"branch":       {branch},
		"organization": {organization},
	}
	_, err := c.paginate(ctx, "/api/project_analyses/search", baseQuery, func(ctx context.Context, query url.Values) (int, pagingInfo, error) {
		var document struct {
			Analyses *[]struct {
				Key      string `json:"key"`
				Revision string `json:"revision"`
			} `json:"analyses"`
			Paging pagingInfo `json:"paging"`
		}
		if err := c.getJSON(ctx, "/api/project_analyses/search", query, &document); err != nil {
			return 0, pagingInfo{}, err
		}
		if document.Analyses == nil {
			return 0, pagingInfo{}, errors.New("Sonar analyses response is missing analyses list")
		}
		items := make([]AnalysisSummary, 0, len(*document.Analyses))
		for _, analysis := range *document.Analyses {
			items = append(items, AnalysisSummary{Key: analysis.Key, Revision: analysis.Revision})
		}
		all = append(all, items...)
		return len(items), document.Paging, nil
	})
	if err != nil {
		return nil, err
	}
	if all == nil {
		all = []AnalysisSummary{}
	}
	return all, nil
}

func (c *HTTPClient) GetGate(ctx context.Context, organization, projectKey, analysisID string) (Gate, error) {
	var document struct {
		ProjectStatus struct {
			Status     string `json:"status"`
			Conditions []struct {
				MetricKey      string `json:"metricKey"`
				Status         string `json:"status"`
				ActualValue    string `json:"actualValue"`
				ErrorThreshold string `json:"errorThreshold"`
				Comparator     string `json:"comparator"`
			} `json:"conditions"`
		} `json:"projectStatus"`
	}
	query := url.Values{
		"projectKey":   {projectKey},
		"analysisId":   {analysisID},
		"organization": {organization},
	}
	if err := c.getJSON(ctx, "/api/qualitygates/project_status", query, &document); err != nil {
		return Gate{}, err
	}
	gate := Gate{
		RawStatus:  strings.TrimSpace(document.ProjectStatus.Status),
		Conditions: make([]GateCondition, 0, len(document.ProjectStatus.Conditions)),
	}
	for _, condition := range document.ProjectStatus.Conditions {
		gate.Conditions = append(gate.Conditions, GateCondition{
			MetricKey:      condition.MetricKey,
			Status:         condition.Status,
			ActualValue:    condition.ActualValue,
			ErrorThreshold: condition.ErrorThreshold,
			Comparator:     condition.Comparator,
		})
	}
	return gate, nil
}

func (c *HTTPClient) SearchIssues(ctx context.Context, organization, projectKey, branch string) ([]RawIssue, error) {
	var all []RawIssue
	seen := map[string]bool{}
	baseQuery := url.Values{
		"projects":     {projectKey},
		"branch":       {branch},
		"organization": {organization},
		"resolved":     {"false"},
		"types":        {"BUG,VULNERABILITY,CODE_SMELL,SECURITY_HOTSPOT"},
	}
	_, err := c.paginate(ctx, "/api/issues/search", baseQuery, func(ctx context.Context, query url.Values) (int, pagingInfo, error) {
		var document struct {
			Issues *[]RawIssue `json:"issues"`
			Paging pagingInfo  `json:"paging"`
		}
		if err := c.getJSON(ctx, "/api/issues/search", query, &document); err != nil {
			return 0, pagingInfo{}, err
		}
		if document.Issues == nil {
			return 0, pagingInfo{}, errors.New("Sonar issues response is missing issues list")
		}
		for _, issue := range *document.Issues {
			if issue.Key == "" {
				return 0, pagingInfo{}, errors.New("Sonar issues response contains an issue without a key")
			}
			if seen[issue.Key] {
				return 0, pagingInfo{}, fmt.Errorf("Sonar issues response contains duplicate issue key %q", issue.Key)
			}
			seen[issue.Key] = true
			all = append(all, issue)
		}
		return len(*document.Issues), document.Paging, nil
	})
	if err != nil {
		return nil, err
	}
	if all == nil {
		all = []RawIssue{}
	}
	return all, nil
}
