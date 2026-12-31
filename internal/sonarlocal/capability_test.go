package sonarlocal

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestEvaluateCapabilityMatrix(t *testing.T) {
	cases := []struct {
		name           string
		plan           string
		visibility     string
		mode           string
		wantAllowed    bool
		wantCode       string
		wantPlan       string
		wantVisibility string
		wantMode       string
		wantBranch     string
	}{
		{name: "paid private ci", plan: "PAID", visibility: "private", mode: "ci-based", wantAllowed: true, wantPlan: PlanPaid, wantVisibility: VisibilityPrivate, wantMode: AnalysisModeCI, wantBranch: BranchEligible},
		{name: "paid public ci", plan: "PAID", visibility: "public", mode: "ci-based", wantAllowed: true, wantPlan: PlanPaid, wantVisibility: VisibilityPublic, wantMode: AnalysisModeCI, wantBranch: BranchEligible},
		{name: "team private ci", plan: "TEAM", visibility: "private", mode: "ci-based", wantAllowed: true, wantPlan: PlanTeam, wantVisibility: VisibilityPrivate, wantMode: AnalysisModeCI, wantBranch: BranchEligible},
		{name: "enterprise public ci", plan: "ENTERPRISE", visibility: "public", mode: "ci-based", wantAllowed: true, wantPlan: PlanEnterprise, wantVisibility: VisibilityPublic, wantMode: AnalysisModeCI, wantBranch: BranchEligible},
		{name: "oss public ci eligible", plan: "OSS", visibility: "public", mode: "ci-based", wantAllowed: true, wantPlan: PlanOSS, wantVisibility: VisibilityPublic, wantMode: AnalysisModeCI, wantBranch: BranchEligible},
		{name: "oss private ineligible", plan: "OSS", visibility: "private", mode: "ci-based", wantCode: "project-visibility-ineligible", wantPlan: PlanOSS, wantVisibility: VisibilityPrivate, wantMode: AnalysisModeCI, wantBranch: BranchIneligible},
		{name: "oss unknown visibility blocked", plan: "OSS", visibility: "", mode: "ci-based", wantCode: "project-visibility-unknown", wantPlan: PlanOSS, wantVisibility: CapabilityUnknown, wantMode: AnalysisModeCI, wantBranch: CapabilityUnknown},
		{name: "oss not-evaluated visibility blocked", plan: "OSS", visibility: CapabilityNotEvaluated, mode: "ci-based", wantCode: "project-visibility-unknown", wantPlan: PlanOSS, wantVisibility: CapabilityNotEvaluated, wantMode: AnalysisModeCI, wantBranch: CapabilityUnknown},
		{name: "free blocked", plan: "FREE", visibility: "public", mode: "ci-based", wantCode: "plan-isolation-unavailable", wantPlan: PlanFree, wantVisibility: VisibilityPublic, wantMode: AnalysisModeCI, wantBranch: BranchIneligible},
		{name: "unknown plan blocked", plan: "SOME-FUTURE", visibility: "public", mode: "ci-based", wantCode: "plan-unknown", wantPlan: CapabilityUnknown, wantVisibility: VisibilityPublic, wantMode: AnalysisModeCI, wantBranch: CapabilityUnknown},
		{name: "empty plan blocked", plan: "", visibility: "public", mode: "ci-based", wantCode: "plan-unknown", wantPlan: CapabilityUnknown, wantVisibility: VisibilityPublic, wantMode: AnalysisModeCI, wantBranch: CapabilityUnknown},
		{name: "unknown visibility blocked", plan: "PAID", visibility: "internal", mode: "ci-based", wantCode: "project-visibility-unknown", wantPlan: PlanPaid, wantVisibility: CapabilityUnknown, wantMode: AnalysisModeCI, wantBranch: CapabilityUnknown},
		{name: "unverified visibility blocked", plan: "PAID", visibility: CapabilityNotEvaluated, mode: "ci-based", wantCode: "capability-unverified", wantPlan: PlanPaid, wantVisibility: CapabilityNotEvaluated, wantMode: AnalysisModeCI, wantBranch: CapabilityUnknown},
		{name: "automatic analysis blocked", plan: "OSS", visibility: "public", mode: "automatic", wantCode: "auto-analysis-enabled", wantPlan: PlanOSS, wantVisibility: VisibilityPublic, wantMode: AnalysisModeAutomatic, wantBranch: BranchIneligible},
		{name: "unknown analysis mode blocked", plan: "PAID", visibility: "private", mode: "", wantCode: "analysis-mode-unknown", wantPlan: PlanPaid, wantVisibility: VisibilityPrivate, wantMode: CapabilityUnknown, wantBranch: CapabilityUnknown},
		{name: "not evaluated analysis mode blocked", plan: "PAID", visibility: "private", mode: CapabilityNotEvaluated, wantCode: "analysis-mode-unknown", wantPlan: PlanPaid, wantVisibility: VisibilityPrivate, wantMode: CapabilityNotEvaluated, wantBranch: CapabilityUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision := EvaluateCapability(CapabilityEvidence{
				Plan: tc.plan, ProjectVisibility: tc.visibility, AnalysisMode: tc.mode,
				BranchAnalysis: BranchIneligible,
			})
			if decision.Allowed != tc.wantAllowed {
				t.Fatalf("Allowed = %v, want %v (%+v)", decision.Allowed, tc.wantAllowed, decision)
			}
			if decision.Code != tc.wantCode {
				t.Fatalf("Code = %q, want %q", decision.Code, tc.wantCode)
			}
			if decision.Evidence.Plan != tc.wantPlan || decision.Evidence.ProjectVisibility != tc.wantVisibility ||
				decision.Evidence.AnalysisMode != tc.wantMode || decision.Evidence.BranchAnalysis != tc.wantBranch {
				t.Fatalf("Evidence = %+v", decision.Evidence)
			}
			if decision.Allowed && decision.Code != "" {
				t.Fatalf("allowed decision should not carry failure code: %+v", decision)
			}
			if !decision.Allowed && decision.Message == "" {
				t.Fatalf("blocked decision must explain remediation direction: %+v", decision)
			}
		})
	}
}

func TestNormalizeCapabilityValues(t *testing.T) {
	for input, want := range map[string]string{
		"PAID": PlanPaid, " paid ": PlanPaid, "FREE": PlanFree, "OSS": PlanOSS,
		"TEAM": PlanTeam, "ENTERPRISE": PlanEnterprise, "something": CapabilityUnknown, "": CapabilityUnknown,
	} {
		if got := NormalizePlan(input); got != want {
			t.Errorf("NormalizePlan(%q) = %q, want %q", input, got, want)
		}
	}
	for input, want := range map[string]string{"public": VisibilityPublic, " PRIVATE ": VisibilityPrivate, "": CapabilityUnknown, "internal": CapabilityUnknown} {
		if got := NormalizeVisibility(input); got != want {
			t.Errorf("NormalizeVisibility(%q) = %q, want %q", input, got, want)
		}
	}
	for input, want := range map[string]string{"ci-based": AnalysisModeCI, " AUTOMATIC ": AnalysisModeAutomatic, "": CapabilityUnknown, "unknown": CapabilityUnknown} {
		if got := NormalizeAnalysisMode(input); got != want {
			t.Errorf("NormalizeAnalysisMode(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestHTTPClientCapabilityResponsesMatchPublicContractShapes(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/navigation/organization":
			_, _ = w.Write([]byte(`{"organization":{"projectVisibility":"public","subscription":"PAID"}}`))
		case "/api/components/show":
			_, _ = w.Write([]byte(`{"component":{"organization":"org","key":"proj","qualifier":"TRK","visibility":"public"}}`))
		case "/api/settings/values":
			_, _ = w.Write([]byte(`{"settings":[{"key":"sonar.autoscan.enabled","value":"false","parentValue":"true"}]}`))
		default:
			http.NotFound(w, r)
		}
	})
	client := testClient(t, handler, HTTPOptions{})
	org, err := client.CheckOrganization(context.Background(), "org")
	if err != nil || org.Subscription != "PAID" || NormalizePlan(org.Subscription) != PlanPaid {
		t.Fatalf("organization = %+v, %v", org, err)
	}
	project, err := client.CheckProject(context.Background(), "org", "proj")
	if err != nil || project.Visibility != VisibilityPublic {
		t.Fatalf("project = %+v, %v", project, err)
	}
	mode, err := client.CheckAnalysisMode(context.Background(), "org", "proj")
	if err != nil || mode.Mode != AnalysisModeCI || !mode.SettingPresent {
		t.Fatalf("analysis mode = %+v, %v", mode, err)
	}
	for raw, want := range map[string]string{
		`{"organization":{"key":"org","subscription":"FREE"}}`:   PlanFree,
		`{"organization":{"key":"org","subscription":"OSS"}}`:    PlanOSS,
		`{"organization":{"key":"org","subscription":"PAID"}}`:   PlanPaid,
		`{"organization":{"key":"org","subscription":"FUTURE"}}`: CapabilityUnknown,
	} {
		server := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(raw))
		}), HTTPOptions{})
		got, err := server.CheckOrganization(context.Background(), "org")
		if err != nil || NormalizePlan(got.Subscription) != want {
			t.Errorf("subscription %s = %+v, %v", raw, got, err)
		}
	}
}

func TestHTTPClientCheckAnalysisModeFailClosedCases(t *testing.T) {
	cases := []struct {
		name        string
		body        string
		wantMode    string
		wantPresent bool
		wantErr     bool
	}{
		{name: "explicit false", body: `{"settings":[{"key":"sonar.autoscan.enabled","value":"false"}]}`, wantMode: AnalysisModeCI, wantPresent: true},
		{name: "explicit true", body: `{"settings":[{"key":"sonar.autoscan.enabled","value":"true"}]}`, wantMode: AnalysisModeAutomatic, wantPresent: true},
		{name: "false values array", body: `{"settings":[{"key":"sonar.autoscan.enabled","values":["false"]}]}`, wantMode: AnalysisModeCI, wantPresent: true},
		{name: "missing setting", body: `{"settings":[]}`, wantMode: CapabilityUnknown, wantPresent: false},
		{name: "empty value", body: `{"settings":[{"key":"sonar.autoscan.enabled","value":""}]}`, wantMode: CapabilityUnknown, wantPresent: true},
		{name: "unknown value", body: `{"settings":[{"key":"sonar.autoscan.enabled","value":"maybe"}]}`, wantMode: CapabilityUnknown, wantPresent: true},
		{name: "unrelated setting only", body: `{"settings":[{"key":"sonar.other","value":"false"}]}`, wantMode: CapabilityUnknown, wantPresent: false},
		{name: "duplicate setting", body: `{"settings":[{"key":"sonar.autoscan.enabled","value":"false"},{"key":"sonar.autoscan.enabled","value":"true"}]}`, wantErr: true},
		{name: "multiple values", body: `{"settings":[{"key":"sonar.autoscan.enabled","values":["false","true"]}]}`, wantErr: true},
		{name: "missing settings field", body: `{}`, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}), HTTPOptions{})
			mode, err := client.CheckAnalysisMode(context.Background(), "org", "proj")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %+v", mode)
				}
				return
			}
			if err != nil || mode.Mode != tc.wantMode || mode.SettingPresent != tc.wantPresent {
				t.Fatalf("analysis mode = %+v, %v; want mode=%s present=%v", mode, err, tc.wantMode, tc.wantPresent)
			}
		})
	}
}

func TestRunnerCapabilityMatrixAndAnalysisModeFailures(t *testing.T) {
	t.Run("PAID private project succeeds with capability evidence", func(t *testing.T) {
		s := newScenario(t)
		s.server.org.Subscription = PlanPaid
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusPassed || result.ExitCode != ExitSuccess {
			t.Fatalf("PAID submit result: %+v", result)
		}
		if result.Capability.Plan != PlanPaid || result.Capability.ProjectVisibility != VisibilityPrivate ||
			result.Capability.AnalysisMode != AnalysisModeCI || result.Capability.BranchAnalysis != BranchEligible {
			t.Fatalf("capability evidence = %+v", result.Capability)
		}
		checkResult(t, result)
	})
	t.Run("OSS public eligible", func(t *testing.T) {
		s := newScenario(t)
		s.server.org.Subscription = PlanOSS
		s.server.project.Visibility = VisibilityPublic
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusPassed || result.Capability.Plan != PlanOSS || result.Capability.BranchAnalysis != BranchEligible {
			t.Fatalf("OSS public result: %+v", result)
		}
		checkResult(t, result)
	})
	t.Run("OSS private ineligible", func(t *testing.T) {
		s := newScenario(t)
		s.server.org.Subscription = PlanOSS
		s.server.project.Visibility = VisibilityPrivate
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusBlocked || !hasDiagnostic(result, "project-visibility-ineligible", "error") {
			t.Fatalf("OSS private result: %+v", result)
		}
		if result.Capability.Plan != PlanOSS || result.Capability.ProjectVisibility != VisibilityPrivate || result.Capability.BranchAnalysis != BranchIneligible {
			t.Fatalf("OSS private capability: %+v", result.Capability)
		}
		if s.tools.calls != 0 || s.scanner.calls != 0 || result.Submission.UploadAttempted {
			t.Fatal("ineligible OSS project must not upload")
		}
		checkResult(t, result)
	})
	t.Run("unknown plan blocked", func(t *testing.T) {
		s := newScenario(t)
		s.server.org.Subscription = "FUTURE"
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusBlocked || !hasDiagnostic(result, "plan-unknown", "error") {
			t.Fatalf("unknown plan result: %+v", result)
		}
		if !strings.Contains(diagnosticText(result), "IDE Connected Mode") {
			t.Fatalf("unknown plan must direct to IDE Connected Mode: %+v", result.Diagnostics)
		}
		checkResult(t, result)
	})
	t.Run("unknown project visibility blocked", func(t *testing.T) {
		s := newScenario(t)
		s.server.project.Visibility = ""
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusBlocked || !hasDiagnostic(result, "project-visibility-unknown", "error") {
			t.Fatalf("unknown visibility result: %+v", result)
		}
		if s.tools.calls != 0 || s.scanner.calls != 0 {
			t.Fatal("unknown visibility must not upload")
		}
		checkResult(t, result)
	})
	t.Run("automatic analysis blocked", func(t *testing.T) {
		s := newScenario(t)
		s.server.analysisMode = AnalysisModeAutomatic
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusBlocked || !hasDiagnostic(result, "auto-analysis-enabled", "error") {
			t.Fatalf("automatic analysis result: %+v", result)
		}
		if result.Capability.AnalysisMode != AnalysisModeAutomatic || result.Capability.BranchAnalysis != BranchIneligible {
			t.Fatalf("automatic capability: %+v", result.Capability)
		}
		if s.tools.calls != 0 || s.scanner.calls != 0 {
			t.Fatal("automatic analysis must not upload")
		}
		checkResult(t, result)
	})
	t.Run("unknown analysis mode blocked", func(t *testing.T) {
		s := newScenario(t)
		s.server.analysisMode = CapabilityUnknown
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusBlocked || !hasDiagnostic(result, "analysis-mode-unknown", "error") {
			t.Fatalf("unknown analysis mode result: %+v", result)
		}
		if s.tools.calls != 0 || s.scanner.calls != 0 {
			t.Fatal("unknown analysis mode must not upload")
		}
		checkResult(t, result)
	})
	t.Run("analysis mode API error unavailable", func(t *testing.T) {
		s := newScenario(t)
		s.server.analysisModeErr = errors.New("settings api failed")
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusUnavailable || !hasDiagnostic(result, "api-unavailable", "error") {
			t.Fatalf("analysis mode API error result: %+v", result)
		}
		if result.Capability.AnalysisMode != CapabilityUnknown {
			t.Fatalf("analysis mode error capability: %+v", result.Capability)
		}
		checkResult(t, result)
	})
	t.Run("analysis mode auth error blocked", func(t *testing.T) {
		s := newScenario(t)
		s.server.analysisModeErr = ErrAuthentication
		request := s.request(true, "secret-token")
		request.Target = testTarget
		result := s.runner.Run(context.Background(), request)
		if result.Status != StatusBlocked || !hasDiagnostic(result, "auth-rejected", "error") {
			t.Fatalf("analysis mode auth error result: %+v", result)
		}
		checkResult(t, result)
	})
}
