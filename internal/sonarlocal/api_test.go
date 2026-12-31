package sonarlocal

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testClient(t *testing.T, handler http.Handler, options HTTPOptions) *HTTPClient {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	options.BaseURL = server.URL
	if options.MaxAttempts == 0 {
		options.MaxAttempts = 2
	}
	if options.BaseDelay == 0 {
		options.BaseDelay = time.Nanosecond
	}
	if options.MaxDelay == 0 {
		options.MaxDelay = time.Nanosecond
	}
	if options.RequestTimeout == 0 {
		options.RequestTimeout = time.Second
	}
	if options.MaxPages == 0 {
		options.MaxPages = 2
	}
	if options.PageSize == 0 {
		options.PageSize = 2
	}
	options.Sleep = func(context.Context, time.Duration) error { return nil }
	client, err := NewHTTPClient(options)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestNewHTTPClientRejectsInvalidBaseURL(t *testing.T) {
	for _, base := range []string{"", "not a url", "://bad", "ftp://example.test"} {
		if _, err := NewHTTPClient(HTTPOptions{BaseURL: base}); err == nil {
			t.Errorf("expected invalid base URL failure for %q", base)
		}
	}
	client, err := NewHTTPClient(HTTPOptions{BaseURL: "https://sonarcloud.io", MaxAttempts: 99, MaxDelay: time.Millisecond})
	if err != nil || client.maxAttempts != 5 || client.pageSize != 100 {
		t.Fatalf("unexpected defaults: %+v %v", client, err)
	}
}

func TestHTTPClientEndpointsUseBearerAndParseResponses(t *testing.T) {
	var authHeader string
	var requests []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		requests = append(requests, r.URL.Path+"?"+r.URL.RawQuery)
		switch r.URL.Path {
		case "/api/navigation/organization":
			if r.URL.Query().Get("organization") != "org" {
				t.Errorf("organization query = %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"organization":{"key":"org","subscription":"TEAM"}}`))
		case "/api/components/show":
			_, _ = w.Write([]byte(`{"component":{"key":"proj","organization":"org","qualifier":"TRK","visibility":"private"}}`))
		case "/api/settings/values":
			if r.URL.Query().Get("component") != "proj" || r.URL.Query().Get("keys") != "sonar.autoscan.enabled" {
				t.Errorf("settings query = %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"settings":[{"key":"sonar.autoscan.enabled","value":"false"}]}`))
		case "/api/project_branches/list":
			_, _ = w.Write([]byte(`{"branches":[{"name":"main","isMain":true},{"name":"feature","isMain":false}]}`))
		case "/api/ce/task":
			_, _ = w.Write([]byte(`{"task":{"id":"AY1","status":"SUCCESS","analysisId":"a1","componentKey":"proj","errorMessage":""}}`))
		case "/api/qualitygates/project_status":
			if r.URL.Query().Get("analysisId") != "a1" {
				t.Errorf("gate analysisId = %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"projectStatus":{"status":"OK","conditions":[{"metricKey":"new_coverage","status":"OK","actualValue":"90","errorThreshold":"80","comparator":"LT"}]}}`))
		default:
			http.NotFound(w, r)
		}
	})
	client := testClient(t, handler, HTTPOptions{Token: "secret-token", PageSize: 100, MaxPages: 5})
	ctx := context.Background()
	org, err := client.CheckOrganization(ctx, "org")
	if err != nil || org.Subscription != "TEAM" {
		t.Fatalf("CheckOrganization = %+v, %v", org, err)
	}
	project, err := client.CheckProject(ctx, "org", "proj")
	if err != nil || project.Key != "proj" || project.Organization != "org" || project.Qualifier != "TRK" || project.Visibility != VisibilityPrivate {
		t.Fatalf("CheckProject = %+v, %v", project, err)
	}
	mode, err := client.CheckAnalysisMode(ctx, "org", "proj")
	if err != nil || mode.Mode != AnalysisModeCI || !mode.SettingPresent {
		t.Fatalf("CheckAnalysisMode = %+v, %v", mode, err)
	}
	branches, err := client.ListBranches(ctx, "org", "proj")
	if err != nil || len(branches) != 2 || branches[0].Name != "main" || !branches[0].IsMain || branches[1].Name != "feature" {
		t.Fatalf("ListBranches = %+v, %v", branches, err)
	}
	task, err := client.GetTask(ctx, "AY1")
	if err != nil || task.ID != "AY1" || task.Status != "SUCCESS" || task.AnalysisID != "a1" || task.ComponentKey != "proj" {
		t.Fatalf("GetTask = %+v, %v", task, err)
	}
	gate, err := client.GetGate(ctx, "org", "proj", "a1")
	if err != nil || gate.RawStatus != "OK" || len(gate.Conditions) != 1 || gate.Conditions[0].MetricKey != "new_coverage" {
		t.Fatalf("GetGate = %+v, %v", gate, err)
	}
	if authHeader != "Bearer secret-token" {
		t.Fatalf("Authorization header = %q", authHeader)
	}
	if len(requests) < 6 {
		t.Fatalf("requests not observed: %v", requests)
	}
}

func issueJSON(key string) string {
	return `{"key":"` + key + `","rule":"go:S1","type":"CODE_SMELL","severity":"MAJOR","component":"proj:a.go","project":"proj","line":1,"message":"m"}`
}

func TestHTTPClientIssuesAndAnalysesPaginationComplete(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("p")
		switch r.URL.Path {
		case "/api/issues/search":
			if r.URL.Query().Get("resolved") != "false" || !strings.Contains(r.URL.Query().Get("types"), "VULNERABILITY") {
				t.Errorf("unexpected issues query: %s", r.URL.RawQuery)
			}
			if page == "1" {
				_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":2,"total":3},"issues":[` + issueJSON("i1") + `,` + issueJSON("i2") + `]}`))
			} else {
				_, _ = w.Write([]byte(`{"paging":{"pageIndex":2,"pageSize":2,"total":3},"issues":[` + issueJSON("i3") + `]}`))
			}
		case "/api/project_analyses/search":
			if page == "1" {
				_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":1,"total":2},"analyses":[{"key":"a1","revision":"r1"}]}`))
			} else {
				_, _ = w.Write([]byte(`{"paging":{"pageIndex":2,"pageSize":1,"total":2},"analyses":[{"key":"a2","revision":"r2"}]}`))
			}
		default:
			http.NotFound(w, r)
		}
	})
	issuesClient := testClient(t, handler, HTTPOptions{PageSize: 2, MaxPages: 3})
	issues, err := issuesClient.SearchIssues(context.Background(), "org", "proj", "target")
	if err != nil || len(issues) != 3 || issues[2].Key != "i3" {
		t.Fatalf("SearchIssues = %+v, %v", issues, err)
	}
	analysesClient := testClient(t, handler, HTTPOptions{PageSize: 1, MaxPages: 3})
	analyses, err := analysesClient.SearchAnalyses(context.Background(), "org", "proj", "target")
	if err != nil || len(analyses) != 2 || analyses[1].Key != "a2" {
		t.Fatalf("SearchAnalyses = %+v, %v", analyses, err)
	}
}

func TestHTTPClientPaginationRejectsIncompleteOrInvalidPages(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
		search  func(*HTTPClient) error
	}{
		{
			name: "empty early page",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("p") == "1" {
					_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":2,"total":3},"issues":[` + issueJSON("i1") + `]}`))
				} else {
					_, _ = w.Write([]byte(`{"paging":{"pageIndex":2,"pageSize":2,"total":3},"issues":[]}`))
				}
			},
			search: func(c *HTTPClient) error {
				_, err := c.SearchIssues(context.Background(), "org", "proj", "target")
				return err
			},
		},
		{
			name: "changed total",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("p") == "1" {
					_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":1,"total":2},"issues":[` + issueJSON("i1") + `]}`))
				} else {
					_, _ = w.Write([]byte(`{"paging":{"pageIndex":2,"pageSize":1,"total":3},"issues":[` + issueJSON("i2") + `]}`))
				}
			},
			search: func(c *HTTPClient) error {
				_, err := c.SearchIssues(context.Background(), "org", "proj", "target")
				return err
			},
		},
		{
			name: "wrong page index",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"paging":{"pageIndex":2,"pageSize":2,"total":1},"issues":[` + issueJSON("i1") + `]}`))
			},
			search: func(c *HTTPClient) error {
				_, err := c.SearchIssues(context.Background(), "org", "proj", "target")
				return err
			},
		},
		{
			name: "invalid paging",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":0,"total":-1},"issues":[]}`))
			},
			search: func(c *HTTPClient) error {
				_, err := c.SearchAnalyses(context.Background(), "org", "proj", "target")
				return err
			},
		},
		{
			name: "too many pages",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":1,"total":10},"issues":[` + issueJSON("i1") + `]}`))
			},
			search: func(c *HTTPClient) error {
				_, err := c.SearchIssues(context.Background(), "org", "proj", "target")
				return err
			},
		},
		{
			name: "duplicate issue key",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":2,"total":2},"issues":[` + issueJSON("same") + `,` + issueJSON("same") + `]}`))
			},
			search: func(c *HTTPClient) error {
				_, err := c.SearchIssues(context.Background(), "org", "proj", "target")
				return err
			},
		},
		{
			name: "missing issue key",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":2,"total":1},"issues":[{"rule":"r"}]}`))
			},
			search: func(c *HTTPClient) error {
				_, err := c.SearchIssues(context.Background(), "org", "proj", "target")
				return err
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testClient(t, tc.handler, HTTPOptions{PageSize: 2, MaxPages: 2})
			if err := tc.search(client); err == nil {
				t.Fatal("expected pagination failure")
			}
		})
	}
	zeroHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":2,"total":0},"issues":[]}`))
	})
	client := testClient(t, zeroHandler, HTTPOptions{PageSize: 2, MaxPages: 2})
	issues, err := client.SearchIssues(context.Background(), "org", "proj", "target")
	if err != nil || len(issues) != 0 || issues == nil {
		t.Fatalf("zero findings should be valid empty array: %+v, %v", issues, err)
	}
}

func TestHTTPClientRetriesAndClassifiesErrorsWithoutLeakingToken(t *testing.T) {
	t.Run("retry then success", func(t *testing.T) {
		var calls atomic.Int32
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) < 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"errors":[{"msg":"temporary"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"organization":{"subscription":"TEAM"}}`))
		})
		client := testClient(t, handler, HTTPOptions{MaxAttempts: 3})
		org, err := client.CheckOrganization(context.Background(), "org")
		if err != nil || org.Subscription != "TEAM" || calls.Load() != 3 {
			t.Fatalf("retry result = %+v, %v, calls=%d", org, err, calls.Load())
		}
	})
	t.Run("rate limit retry then success", func(t *testing.T) {
		var calls atomic.Int32
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"errors":[{"msg":"busy"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"organization":{"subscription":"TEAM"}}`))
		})
		client := testClient(t, handler, HTTPOptions{MaxAttempts: 2})
		if _, err := client.CheckOrganization(context.Background(), "org"); err != nil || calls.Load() != 2 {
			t.Fatalf("rate retry failed: %v calls=%d", err, calls.Load())
		}
	})
	t.Run("auth error redacts token and is not retried", func(t *testing.T) {
		var calls atomic.Int32
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"errors":[{"msg":"invalid token secret-token"}]}`))
		})
		client := testClient(t, handler, HTTPOptions{Token: "secret-token", MaxAttempts: 3})
		_, err := client.CheckOrganization(context.Background(), "org")
		if !errors.Is(err, ErrAuthentication) || calls.Load() != 1 {
			t.Fatalf("auth error = %v calls=%d", err, calls.Load())
		}
		if strings.Contains(err.Error(), "secret-token") || !strings.Contains(err.Error(), "[redacted]") {
			t.Fatalf("error leaked credential: %v", err)
		}
	})
	t.Run("validation error not retried", func(t *testing.T) {
		var calls atomic.Int32
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errors":[{"msg":"bad request"}]}`))
		})
		client := testClient(t, handler, HTTPOptions{MaxAttempts: 3})
		if _, err := client.CheckOrganization(context.Background(), "org"); err == nil || calls.Load() != 1 {
			t.Fatalf("validation error = %v calls=%d", err, calls.Load())
		}
	})
	t.Run("timeout", func(t *testing.T) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(80 * time.Millisecond)
			_, _ = w.Write([]byte(`{"organization":{"subscription":"TEAM"}}`))
		})
		client := testClient(t, handler, HTTPOptions{MaxAttempts: 1, RequestTimeout: 10 * time.Millisecond})
		if _, err := client.CheckOrganization(context.Background(), "org"); err == nil {
			t.Fatal("timeout should fail")
		}
	})
	t.Run("invalid json and missing fields", func(t *testing.T) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`not-json`))
		})
		client := testClient(t, handler, HTTPOptions{MaxAttempts: 1})
		if _, err := client.CheckOrganization(context.Background(), "org"); err == nil {
			t.Fatal("invalid json should fail")
		}
	})
	for name, handler := range map[string]http.HandlerFunc{
		"missing subscription": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"organization":{}}`))
		},
		"project missing key": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"component":{}}`))
		},
		"empty task": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"task":{}}`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			client := testClient(t, handler, HTTPOptions{MaxAttempts: 1})
			var err error
			switch name {
			case "missing subscription":
				_, err = client.CheckOrganization(context.Background(), "org")
			case "project missing key":
				_, err = client.CheckProject(context.Background(), "org", "proj")
			default:
				_, err = client.GetTask(context.Background(), "AY1")
			}
			if err == nil {
				t.Fatal("expected response validation error")
			}
		})
	}
	t.Run("organization key mismatch", func(t *testing.T) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"organization":{"key":"other","subscription":"TEAM"}}`))
		})
		client := testClient(t, handler, HTTPOptions{MaxAttempts: 1})
		if _, err := client.CheckOrganization(context.Background(), "org"); err == nil {
			t.Fatal("organization mismatch should fail")
		}
	})
	t.Run("retry exhaustion returns error", func(t *testing.T) {
		var calls atomic.Int32
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		})
		client := testClient(t, handler, HTTPOptions{MaxAttempts: 2})
		if _, err := client.CheckOrganization(context.Background(), "org"); err == nil || calls.Load() != 2 {
			t.Fatalf("retry exhaustion error=%v calls=%d", err, calls.Load())
		}
	})
	t.Run("context canceled", func(t *testing.T) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
		client := testClient(t, handler, HTTPOptions{MaxAttempts: 2})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := client.CheckOrganization(ctx, "org"); err == nil {
			t.Fatal("canceled context should fail")
		}
	})
}

func TestHTTPClientErrorBodyWithoutJSON(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("not found"))
	})
	client := testClient(t, handler, HTTPOptions{MaxAttempts: 1})
	_, err := client.CheckProject(context.Background(), "org", "proj")
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("unexpected error: %v", err)
	}
	data, _ := json.Marshal(err.Error())
	if len(data) == 0 {
		t.Fatal("error should serialize")
	}
}

func TestHTTPClientRejectsRedirectsOffApprovedHostBeforeForwardingCredentials(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		_, _ = w.Write([]byte(`{"organization":{"key":"org","subscription":"TEAM"}}`))
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
	}))
	defer source.Close()
	client, err := NewHTTPClient(HTTPOptions{
		BaseURL: source.URL, Token: "super-secret-token", MaxAttempts: 1,
		RequestTimeout: time.Second,
		Sleep:          func(context.Context, time.Duration) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.CheckOrganization(context.Background(), "org")
	if err == nil {
		t.Fatal("cross-host redirect must fail")
	}
	if targetHits.Load() != 0 {
		t.Fatalf("redirect target received %d requests with credentials", targetHits.Load())
	}
	if strings.Contains(err.Error(), "super-secret-token") {
		t.Fatalf("redirect error leaked credential: %v", err)
	}
}

func TestHTTPClientAllowsSameOriginRedirectWithCredentials(t *testing.T) {
	var authHeader string
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, server.URL+"/api/navigation/organization?organization=org", http.StatusFound)
			return
		}
		authHeader = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"organization":{"key":"org","subscription":"TEAM"}}`))
	}))
	defer server.Close()
	client, err := NewHTTPClient(HTTPOptions{
		BaseURL: server.URL, Token: "secret-token", MaxAttempts: 1,
		RequestTimeout: time.Second,
		Sleep:          func(context.Context, time.Duration) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	// Same-origin redirects are bounded by the approved origin check; verify by
	// invoking the redirect target through a path that redirects.
	request, err := http.NewRequest(http.MethodGet, server.URL+"/redirect", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer secret-token")
	response, err := client.client.Do(request)
	if err != nil {
		t.Fatalf("same-origin redirect should be allowed: %v", err)
	}
	_ = response.Body.Close()
	if authHeader != "Bearer secret-token" {
		t.Fatalf("same-origin redirect Authorization = %q", authHeader)
	}
}

func TestHTTPClientRejectsMissingMalformedBranchAndCollectionFields(t *testing.T) {
	cases := []struct {
		name string
		body string
		call func(*HTTPClient) error
	}{
		{
			name: "missing branches field", body: `{}`,
			call: func(c *HTTPClient) error { _, err := c.ListBranches(context.Background(), "org", "proj"); return err },
		},
		{
			name: "empty branches", body: `{"branches":[]}`,
			call: func(c *HTTPClient) error { _, err := c.ListBranches(context.Background(), "org", "proj"); return err },
		},
		{
			name: "duplicate branches", body: `{"branches":[{"name":"main","isMain":true},{"name":"main","isMain":false}]}`,
			call: func(c *HTTPClient) error { _, err := c.ListBranches(context.Background(), "org", "proj"); return err },
		},
		{
			name: "missing main branch", body: `{"branches":[{"name":"feature","isMain":false}]}`,
			call: func(c *HTTPClient) error { _, err := c.ListBranches(context.Background(), "org", "proj"); return err },
		},
		{
			name: "missing issues field", body: `{"paging":{"pageIndex":1,"pageSize":2,"total":0}}`,
			call: func(c *HTTPClient) error {
				_, err := c.SearchIssues(context.Background(), "org", "proj", "target")
				return err
			},
		},
		{
			name: "missing analyses field", body: `{"paging":{"pageIndex":1,"pageSize":2,"total":0}}`,
			call: func(c *HTTPClient) error {
				_, err := c.SearchAnalyses(context.Background(), "org", "proj", "target")
				return err
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			})
			client := testClient(t, handler, HTTPOptions{PageSize: 2, MaxPages: 2})
			if err := tc.call(client); err == nil {
				t.Fatal("expected malformed response failure")
			}
		})
	}
	validHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"branches":[{"name":"main","isMain":true},{"name":"feature","isMain":false}]}`))
	})
	client := testClient(t, validHandler, HTTPOptions{PageSize: 2, MaxPages: 2})
	branches, err := client.ListBranches(context.Background(), "org", "proj")
	if err != nil || len(branches) != 2 {
		t.Fatalf("valid branches = %+v, %v", branches, err)
	}
}

func TestHTTPClientPaginationRejectsPartialPagesAndPageSizeDrift(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{
			name: "partial non-final page",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("p") == "1" {
					_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":2,"total":4},"issues":[` + issueJSON("i1") + `]}`))
				} else {
					_, _ = w.Write([]byte(`{"paging":{"pageIndex":2,"pageSize":2,"total":4},"issues":[` + issueJSON("i2") + `]}`))
				}
			},
		},
		{
			name: "duplicate issue across pages",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("p") == "1" {
					_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":2,"total":3},"issues":[` + issueJSON("i1") + `,` + issueJSON("i2") + `]}`))
				} else {
					_, _ = w.Write([]byte(`{"paging":{"pageIndex":2,"pageSize":2,"total":3},"issues":[` + issueJSON("i2") + `]}`))
				}
			},
		},
		{
			name: "response page size drift",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":1,"total":1},"issues":[` + issueJSON("i1") + `]}`))
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testClient(t, tc.handler, HTTPOptions{PageSize: 2, MaxPages: 3})
			if _, err := client.SearchIssues(context.Background(), "org", "proj", "target"); err == nil {
				t.Fatal("expected pagination failure")
			}
		})
	}
}
