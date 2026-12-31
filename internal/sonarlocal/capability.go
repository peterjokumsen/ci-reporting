package sonarlocal

import "strings"

// CapabilityDecision is the deterministic result of evaluating SonarCloud
// plan/subscription, project visibility and analysis-mode evidence before upload.
type CapabilityDecision struct {
	Evidence CapabilityEvidence
	Allowed  bool
	Code     string
	Message  string
}

// NormalizePlan maps observed SonarCloud organization subscription values.
// The public v1 API returns FREE or PAID for /api/navigation/organization;
// explicit OSS is accepted only if the API actually reports it, never inferred
// from public visibility alone.
func NormalizePlan(raw string) string {
	switch normalized := strings.ToUpper(strings.TrimSpace(raw)); normalized {
	case PlanFree, PlanOSS, PlanPaid, PlanTeam, PlanEnterprise:
		return normalized
	default:
		return CapabilityUnknown
	}
}

// NormalizeVisibility normalizes project visibility evidence.
func NormalizeVisibility(raw string) string {
	switch normalized := strings.ToLower(strings.TrimSpace(raw)); normalized {
	case VisibilityPublic, VisibilityPrivate:
		return normalized
	default:
		return CapabilityUnknown
	}
}

// NormalizeAnalysisMode normalizes explicit CI-based/automatic analysis evidence.
func NormalizeAnalysisMode(raw string) string {
	switch normalized := strings.ToLower(strings.TrimSpace(raw)); normalized {
	case AnalysisModeCI, AnalysisModeAutomatic:
		return normalized
	default:
		return CapabilityUnknown
	}
}

// EvaluateCapability deterministically models plan/project/analysis-mode
// eligibility. Unknown, automatic, unsupported or unverified states fail closed
// and direct developers to IDE Connected Mode instead of changing owner settings.
func EvaluateCapability(evidence CapabilityEvidence) CapabilityDecision {
	decision := CapabilityDecision{}
	if evidence.Plan == CapabilityNotEvaluated {
		decision.Evidence.Plan = CapabilityNotEvaluated
	} else {
		decision.Evidence.Plan = NormalizePlan(evidence.Plan)
	}
	if evidence.ProjectVisibility == CapabilityNotEvaluated {
		decision.Evidence.ProjectVisibility = CapabilityNotEvaluated
	} else {
		decision.Evidence.ProjectVisibility = NormalizeVisibility(evidence.ProjectVisibility)
	}
	if evidence.AnalysisMode == CapabilityNotEvaluated {
		decision.Evidence.AnalysisMode = CapabilityNotEvaluated
	} else {
		decision.Evidence.AnalysisMode = NormalizeAnalysisMode(evidence.AnalysisMode)
	}
	decision.Evidence.BranchAnalysis = CapabilityUnknown

	switch decision.Evidence.Plan {
	case PlanFree:
		decision.Evidence.BranchAnalysis = BranchIneligible
		decision.Code = "plan-isolation-unavailable"
		decision.Message = "Current SonarCloud subscription FREE supports main-branch analysis only and cannot verify isolated branch analysis; blocked. Use IDE Connected Mode instead."
		return decision
	case PlanOSS:
		switch decision.Evidence.ProjectVisibility {
		case CapabilityNotEvaluated, CapabilityUnknown:
			decision.Code = "project-visibility-unknown"
			decision.Message = "Project visibility is unknown; OSS branch-analysis eligibility cannot be verified. Blocked; use IDE Connected Mode instead."
			return decision
		case VisibilityPrivate:
			decision.Evidence.BranchAnalysis = BranchIneligible
			decision.Code = "project-visibility-ineligible"
			decision.Message = "SonarCloud OSS plan grants branch analysis only to public projects; this project is not verifiably public. Blocked; use IDE Connected Mode instead."
			return decision
		}
	case PlanPaid, PlanTeam, PlanEnterprise:
		if decision.Evidence.ProjectVisibility == CapabilityUnknown {
			decision.Code = "project-visibility-unknown"
			decision.Message = "Project visibility is unknown and capability cannot be verified. Blocked; use IDE Connected Mode instead."
			return decision
		}
	default:
		decision.Code = "plan-unknown"
		decision.Message = "SonarCloud organization plan is unknown or unverified; branch analysis eligibility cannot be confirmed. Blocked; use IDE Connected Mode instead."
		return decision
	}
	switch decision.Evidence.AnalysisMode {
	case AnalysisModeAutomatic:
		decision.Evidence.BranchAnalysis = BranchIneligible
		decision.Code = "auto-analysis-enabled"
		decision.Message = "Automatic analysis is enabled for this project; CI-based branch analysis is unsupported and can fail. Disable automatic analysis in project settings (owner-only) or use IDE Connected Mode instead."
		return decision
	case AnalysisModeCI:
		if decision.Evidence.ProjectVisibility == CapabilityNotEvaluated {
			decision.Evidence.BranchAnalysis = CapabilityUnknown
			decision.Code = "capability-unverified"
			decision.Message = "Project capability was not evaluated. Blocked; use IDE Connected Mode instead."
			return decision
		}
		decision.Evidence.BranchAnalysis = BranchEligible
		decision.Allowed = true
		return decision
	default:
		decision.Evidence.BranchAnalysis = CapabilityUnknown
		decision.Code = "analysis-mode-unknown"
		decision.Message = "Project analysis mode is unknown or unverified; CI-based branch analysis eligibility cannot be confirmed. Blocked; use IDE Connected Mode instead."
		return decision
	}
}
