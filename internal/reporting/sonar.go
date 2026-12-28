package reporting

import (
	"strconv"
	"strings"
)

type sonarGateDocument struct {
	ProjectStatus struct {
		Status string `json:"status"`
	} `json:"projectStatus"`
}

type sonarAnalysesDocument struct {
	Analyses []struct {
		Key      string `json:"key"`
		Revision string `json:"revision"`
	} `json:"analyses"`
}

type sonarPullRequest struct {
	Key    string `json:"key"`
	Status struct {
		QualityGateStatus string `json:"qualityGateStatus"`
	} `json:"status"`
	Commit struct {
		SHA string `json:"sha"`
	} `json:"commit"`
	AnalysisDate string `json:"analysisDate"`
}

type sonarPullRequestsDocument struct {
	PullRequests []sonarPullRequest `json:"pullRequests"`
}

func (builder *dashboardBuilder) buildSonar() Sonar {
	config := builder.config.Sonar
	if config == nil {
		reason := "No quality provider configured."
		return Sonar{Status: "not-applicable", Reason: &reason}
	}
	sonar := Sonar{Status: "unavailable", Reason: stringPtr("SonarCloud evidence is unavailable"), ProjectKey: config.ProjectKey}
	jobStatus, jobReason := builder.jobStatus(config.Job)
	if jobStatus != "success" {
		reason := config.Job + " job did not succeed, so SonarCloud evidence was not accepted"
		if jobStatus == "skipped" {
			reason = config.Job + " job was skipped, so SonarCloud evidence was not produced"
		} else if jobStatus == "cancelled" {
			reason = config.Job + " job was cancelled before SonarCloud evidence was produced"
		} else if jobReason != nil {
			reason = "SonarCloud evidence is unavailable: " + *jobReason
		}
		sonar.Status = coverageStatusForJob(jobStatus)
		sonar.Reason = &reason
		builder.addDiagnostic("warning", sonarMissingEvidence, reason, stringPtr(config.Job), nil)
		return sonar
	}
	if pr := builder.evidence.findPRNumber(); pr != nil {
		return builder.buildPullRequestSonar(sonar, *pr)
	}
	return builder.buildBranchSonar(sonar)
}

func (builder *dashboardBuilder) buildPullRequestSonar(sonar Sonar, pr int) Sonar {
	var pullRequests sonarPullRequestsDocument
	found, err := readOptionalJSON(builder.evidence.file("sonar-pull-requests.json"), &pullRequests)
	if err != nil {
		reason := "SonarCloud pull request evidence could not be parsed"
		sonar.Reason = &reason
		builder.addDiagnostic("warning", sonarInvalidEvidence, reason, stringPtr(builder.config.Sonar.Job), nil)
		return sonar
	}
	prKey := strconv.Itoa(pr)
	var matched *sonarPullRequest
	for index := range pullRequests.PullRequests {
		entry := &pullRequests.PullRequests[index]
		if entry.Key == prKey {
			matched = entry
			break
		}
	}
	if !found || matched == nil {
		reason := "SonarCloud pull request analysis evidence was not found for this candidate"
		sonar.Reason = &reason
		builder.addDiagnostic("warning", sonarMissingEvidence, reason, stringPtr(builder.config.Sonar.Job), nil)
		return sonar
	}
	gateRaw := strings.TrimSpace(matched.Status.QualityGateStatus)
	if gateRaw == "" {
		reason := "SonarCloud pull request quality gate status is unavailable"
		sonar.Reason = &reason
		builder.addDiagnostic("warning", sonarMissingEvidence, reason, stringPtr(builder.config.Sonar.Job), nil)
		return sonar
	}
	headSHA := strings.TrimSpace(builder.evidence.Run.HeadSHA)
	if headSHA == "" || !strings.EqualFold(strings.TrimSpace(matched.Commit.SHA), headSHA) {
		reason := "SonarCloud pull request analysis commit does not match the source commit"
		sonar.Reason = &reason
		builder.addDiagnostic("warning", sonarEvidenceMismatch, reason, stringPtr(builder.config.Sonar.Job), nil)
		return sonar
	}
	sonar.Status = "available"
	sonar.GateStatus = normalizeSonarGateStatus(gateRaw)
	sonar.AnalysisID = builder.matchingAnalysisID(headSHA, false)
	sonar.DashboardURL = "https://sonarcloud.io/dashboard?id=" + sonar.ProjectKey + "&pullRequest=" + prKey
	sonar.Reason = nil
	if sonar.GateStatus == "failed" {
		builder.addDiagnostic("error", sonarGateFailedCode, "SonarCloud quality gate failed for this analysis.", stringPtr(builder.config.Sonar.Job), &sonar.DashboardURL)
	}
	return sonar
}

func (builder *dashboardBuilder) buildBranchSonar(sonar Sonar) Sonar {
	var gate sonarGateDocument
	gateFound, gateErr := readOptionalJSON(builder.evidence.file("sonar-gate.json"), &gate)
	if gateErr != nil {
		reason := "SonarCloud quality gate evidence could not be parsed"
		sonar.Reason = &reason
		builder.addDiagnostic("warning", sonarInvalidEvidence, reason, stringPtr(builder.config.Sonar.Job), nil)
		return sonar
	}
	headSHA := strings.TrimSpace(builder.evidence.Run.HeadSHA)
	analysisID := builder.matchingAnalysisID(headSHA, true)
	if !gateFound || strings.TrimSpace(gate.ProjectStatus.Status) == "" || analysisID == "" {
		reason := "SonarCloud analysis or quality gate evidence matching this commit is unavailable"
		sonar.Reason = &reason
		builder.addDiagnostic("warning", sonarMissingEvidence, reason, stringPtr(builder.config.Sonar.Job), nil)
		return sonar
	}
	sonar.Status = "available"
	sonar.GateStatus = normalizeSonarGateStatus(gate.ProjectStatus.Status)
	sonar.AnalysisID = analysisID
	sonar.DashboardURL = "https://sonarcloud.io/dashboard?id=" + sonar.ProjectKey + "&analysisId=" + analysisID
	sonar.Reason = nil
	if sonar.GateStatus == "failed" {
		builder.addDiagnostic("error", sonarGateFailedCode, "SonarCloud quality gate failed for this analysis.", stringPtr(builder.config.Sonar.Job), &sonar.DashboardURL)
	}
	return sonar
}

func (builder *dashboardBuilder) matchingAnalysisID(headSHA string, required bool) string {
	var analyses sonarAnalysesDocument
	found, err := readOptionalJSON(builder.evidence.file("sonar-analyses.json"), &analyses)
	if err != nil || !found || headSHA == "" {
		if required {
			builder.addDiagnostic("warning", sonarInvalidEvidence, "SonarCloud analysis evidence is unavailable or invalid.", stringPtr(builder.config.Sonar.Job), nil)
		}
		return ""
	}
	for _, analysis := range analyses.Analyses {
		key := strings.TrimSpace(analysis.Key)
		if key == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(analysis.Revision), headSHA) {
			return key
		}
	}
	if required {
		builder.addDiagnostic("warning", sonarEvidenceMismatch, "SonarCloud analysis revision does not match the source commit.", stringPtr(builder.config.Sonar.Job), nil)
	}
	return ""
}

func normalizeSonarGateStatus(value string) string {
	gateStatus := strings.ToLower(strings.TrimSpace(value))
	switch gateStatus {
	case "ok":
		return "passed"
	case "error":
		return "failed"
	case "warn":
		return "warning"
	default:
		if gateStatus == "" {
			return "unknown"
		}
		return gateStatus
	}
}
