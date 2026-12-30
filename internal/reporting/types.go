package reporting

import "strings"

const (
	statusNotRun          = "not-run"
	ciSuccessJob          = "ci-success"
	sonarMissingEvidence  = "missing-sonar-evidence"
	sonarInvalidEvidence  = "invalid-sonar-evidence"
	sonarEvidenceMismatch = "sonar-evidence-mismatch"
	sonarGateFailedCode   = "sonar-gate-failed"
)

// DashboardReport mirrors the public dashboard.json schema version 1.
type DashboardReport struct {
	SchemaVersion   int             `json:"schemaVersion"`
	Kind            string          `json:"kind"`
	GeneratedAt     string          `json:"generatedAt"`
	Repository      string          `json:"repository"`
	Status          string          `json:"status"`
	ReportingStatus string          `json:"reportingStatus"`
	NoAffected      *bool           `json:"noAffected"`
	Run             DashboardRun    `json:"run"`
	Candidate       Candidate       `json:"candidate"`
	Scope           Scope           `json:"scope"`
	Gate            Gate            `json:"gate"`
	Checks          []Check         `json:"checks"`
	Nx              Nx              `json:"nx"`
	Tests           []TestRecord    `json:"tests"`
	Coverage        Coverage        `json:"coverage"`
	Sonar           Sonar           `json:"sonar"`
	Visual          Visual          `json:"visual"`
	Timings         Timings         `json:"timings"`
	Diagnostics     []Diagnostic    `json:"diagnostics"`
	Links           []DashboardLink `json:"links"`
	Producers       []Producer      `json:"producers"`
}

// DashboardRun is the public dashboard run projection (distinct from the raw
// GitHub Actions API evidence shape).
type DashboardRun struct {
	ID             int64    `json:"id"`
	Attempt        int      `json:"attempt"`
	URL            string   `json:"url"`
	Event          string   `json:"event"`
	Workflow       string   `json:"workflow"`
	Status         string   `json:"status"`
	Conclusion     string   `json:"conclusion"`
	Title          string   `json:"title"`
	ElapsedSeconds *float64 `json:"elapsedSeconds"`
}

type Candidate struct {
	SHA         string `json:"sha"`
	Ref         string `json:"ref"`
	BaseRef     string `json:"baseRef"`
	BaseSHA     string `json:"baseSha"`
	PullRequest *int   `json:"pullRequest"`
}

type Scope struct {
	Mode             string       `json:"mode"`
	Reason           string       `json:"reason"`
	ValidationMode   string       `json:"validationMode"`
	ValidationReason string       `json:"validationReason"`
	Base             string       `json:"base"`
	Head             string       `json:"head"`
	IncrementalBase  string       `json:"incrementalBase"`
	CumulativeBase   string       `json:"cumulativeBase"`
	Incremental      ScopeSide    `json:"incremental"`
	Cumulative       ScopeSide    `json:"cumulative"`
	Overlap          ScopeOverlap `json:"overlap"`
}

type ScopeSide struct {
	Mode                      string   `json:"mode"`
	Base                      string   `json:"base"`
	Head                      string   `json:"head"`
	Reason                    string   `json:"reason"`
	Status                    string   `json:"status"`
	PlanStatus                string   `json:"planStatus"`
	Targets                   []string `json:"targets"`
	TaskCount                 *int     `json:"taskCount"`
	AffectedProjects          []string `json:"affectedProjects"`
	AffectedProjectCount      *int     `json:"affectedProjectCount"`
	AffectedProjectsKnown     bool     `json:"affectedProjectsKnown"`
	AffectedProjectsTruncated bool     `json:"affectedProjectsTruncated"`
}

type ScopeOverlap struct {
	Available                  bool     `json:"available"`
	OverlapProjectCount        *int     `json:"overlapProjectCount"`
	CumulativeOnlyProjectCount *int     `json:"cumulativeOnlyProjectCount"`
	CumulativeOnlyProjects     []string `json:"cumulativeOnlyProjects"`
}

type Gate struct {
	Status        string       `json:"status"`
	Authoritative bool         `json:"authoritative"`
	Required      bool         `json:"required"`
	FailedJobs    []string     `json:"failedJobs"`
	Results       []GateResult `json:"results"`
}

type GateResult struct {
	Job      string  `json:"job"`
	Result   string  `json:"result"`
	Status   string  `json:"status"`
	Required bool    `json:"required"`
	Reason   *string `json:"reason"`
}

type Check struct {
	ID              string   `json:"id"`
	Label           string   `json:"label"`
	Producer        string   `json:"producer"`
	Required        bool     `json:"required"`
	Status          string   `json:"status"`
	Reason          *string  `json:"reason"`
	DurationSeconds *float64 `json:"durationSeconds"`
}

type Nx struct {
	Status          string          `json:"status"`
	Reason          *string         `json:"reason"`
	ExecutionMode   string          `json:"executionMode"`
	ExecutionReason string          `json:"executionReason"`
	Cloud           NxCloud         `json:"cloud"`
	Aggregate       NxSummary       `json:"aggregate"`
	Invocations     []any           `json:"invocations"`
	SlowestTasks    []any           `json:"slowestTasks"`
	FailedTasks     []any           `json:"failedTasks"`
	ByProject       []any           `json:"byProject"`
	ByTarget        []any           `json:"byTarget"`
	Timeline        NxTimeline      `json:"timeline"`
	CriticalPath    NxCriticalPath  `json:"criticalPath"`
	ResourceUsage   NxResourceUsage `json:"resourceUsage"`
	Workers         NxWorkers       `json:"workers"`
	Credits         NxCredits       `json:"credits"`
}

type NxCloud struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
	RunURL string `json:"runUrl"`
}

type NxSummary struct {
	Total                   *int     `json:"total"`
	Passed                  *int     `json:"passed"`
	Failed                  *int     `json:"failed"`
	Skipped                 *int     `json:"skipped"`
	Cancelled               *int     `json:"cancelled"`
	Unknown                 *int     `json:"unknown"`
	LocalCacheHits          *int     `json:"localCacheHits"`
	RemoteCacheHits         *int     `json:"remoteCacheHits"`
	CacheMisses             *int     `json:"cacheMisses"`
	NonCacheable            *int     `json:"nonCacheable"`
	UnknownCache            *int     `json:"unknownCache"`
	CacheableObserved       *int     `json:"cacheableObserved"`
	CacheHitRatePercent     *float64 `json:"cacheHitRatePercent"`
	CacheHitRateDenominator string   `json:"cacheHitRateDenominator"`
	TasksAvailable          bool     `json:"tasksAvailable"`
	TasksTruncated          bool     `json:"tasksTruncated"`
	IncompatibleData        bool     `json:"incompatibleData"`
	AvailableInvocations    int      `json:"availableInvocations"`
	UnavailableInvocations  int      `json:"unavailableInvocations"`
	IncompleteInvocations   int      `json:"incompleteInvocations"`
}

type NxTimeline struct {
	Status                 string   `json:"status"`
	Reason                 *string  `json:"reason"`
	SpanSeconds            *float64 `json:"spanSeconds"`
	PeakConcurrency        *float64 `json:"peakConcurrency"`
	SummedTaskSeconds      *float64 `json:"summedTaskSeconds"`
	UnaccountedWallSeconds *float64 `json:"unaccountedWallSeconds"`
}

type NxCriticalPath struct {
	Status          string   `json:"status"`
	Reason          *string  `json:"reason"`
	DurationSeconds *float64 `json:"durationSeconds"`
	Basis           string   `json:"basis"`
	Path            []string `json:"path"`
}

type NxResourceUsage struct {
	Status      string  `json:"status"`
	Mode        string  `json:"mode"`
	Reason      *string `json:"reason"`
	Source      string  `json:"source"`
	SampleCount *int    `json:"sampleCount"`
}

type NxWorkers struct {
	Requested  *int   `json:"requested"`
	Started    *int   `json:"started"`
	StopReason string `json:"stopReason"`
}

type NxCredits struct {
	Measured        *float64 `json:"measured"`
	EstimateCredits *float64 `json:"estimateCredits"`
	EstimateKind    *string  `json:"estimateKind"`
	Reason          *string  `json:"reason"`
}

type TestRecord struct {
	ID       string  `json:"id"`
	Label    string  `json:"label"`
	Platform string  `json:"platform"`
	Producer string  `json:"producer"`
	Status   string  `json:"status"`
	Total    *int    `json:"total"`
	Passed   *int    `json:"passed"`
	Failed   *int    `json:"failed"`
	Skipped  *int    `json:"skipped"`
	Reason   *string `json:"reason"`
}

type CoverageTotals struct {
	LinePercent     *float64 `json:"linePercent"`
	BranchPercent   *float64 `json:"branchPercent"`
	LinesCovered    *int     `json:"linesCovered"`
	LinesTotal      *int     `json:"linesTotal"`
	BranchesCovered *int     `json:"branchesCovered"`
	BranchesTotal   *int     `json:"branchesTotal"`
}

type CoverageReport struct {
	Name string `json:"name"`
	CoverageTotals
}

type CoverageGroup struct {
	ID      string           `json:"id"`
	Label   string           `json:"label"`
	Status  string           `json:"status"`
	Source  string           `json:"source"`
	Totals  *CoverageTotals  `json:"totals"`
	Reports []CoverageReport `json:"reports"`
	Reason  *string          `json:"reason"`
}

type Coverage struct {
	Status string          `json:"status"`
	Reason *string         `json:"reason"`
	Groups []CoverageGroup `json:"groups"`
}

type Sonar struct {
	Status       string  `json:"status"`
	GateStatus   string  `json:"gateStatus"`
	AnalysisID   string  `json:"analysisId"`
	ProjectKey   string  `json:"projectKey"`
	Reason       *string `json:"reason"`
	DashboardURL string  `json:"dashboardUrl"`
}

type VisualCounts struct {
	Changed     int `json:"changed"`
	New         int `json:"new"`
	Removed     int `json:"removed"`
	Unchanged   int `json:"unchanged"`
	NotCompared int `json:"notCompared,omitempty"`
}

type VisualProvenance struct {
	RunID       *int64  `json:"runId"`
	Attempt     *int    `json:"attempt,omitempty"`
	RunURL      string  `json:"runUrl"`
	Commit      string  `json:"commit"`
	Branch      string  `json:"branch"`
	PullRequest *int    `json:"pullRequest"`
	CapturedAt  *string `json:"capturedAt"`
	Status      *string `json:"status"`
	Scope       *string `json:"scope"`
}

type VisualBaseline struct {
	Status     string                  `json:"status"`
	Label      string                  `json:"label"`
	Reason     *string                 `json:"reason"`
	Provenance *VisualProvenance       `json:"provenance"`
	Projects   []VisualBaselineProject `json:"projects,omitempty"`
}

type VisualBaselineProject struct {
	App          string            `json:"app"`
	Status       string            `json:"status"`
	Label        string            `json:"label"`
	Reason       *string           `json:"reason"`
	Workflow     string            `json:"workflow,omitempty"`
	ArtifactName string            `json:"artifactName,omitempty"`
	ArtifactID   *int64            `json:"artifactId,omitempty"`
	Provenance   *VisualProvenance `json:"provenance"`
}

type VisualCapture struct {
	Status   string `json:"status"`
	Scope    string `json:"scope"`
	Complete *bool  `json:"complete"`
}

type VisualProjectCapture struct {
	App        string            `json:"app"`
	Status     string            `json:"status"`
	Scope      string            `json:"scope,omitempty"`
	Complete   *bool             `json:"complete"`
	Reason     *string           `json:"reason"`
	Provenance *VisualProvenance `json:"provenance"`
}

type VisualProjectEvidence struct {
	Retained   bool              `json:"retained"`
	Reason     *string           `json:"reason"`
	Refreshed  *string           `json:"refreshed"`
	Provenance *VisualProvenance `json:"provenance"`
}

type VisualProject struct {
	App      string                 `json:"app"`
	Capture  VisualProjectCapture   `json:"capture"`
	Evidence *VisualProjectEvidence `json:"evidence"`
	Baseline *VisualBaseline        `json:"baseline"`
}

type VisualRetiredProject struct {
	App       string  `json:"app"`
	RetiredAt string  `json:"retiredAt"`
	Reason    *string `json:"reason"`
}

type VisualRetention struct {
	Status             string                 `json:"status"`
	Reason             *string                `json:"reason"`
	RetainedProjects   []string               `json:"retainedProjects"`
	RetiredProjects    []VisualRetiredProject `json:"retiredProjects"`
	ExpiredProjects    []string               `json:"expiredProjects"`
	PrunedProjects     []string               `json:"prunedProjects"`
	MaxProjects        *int                   `json:"maxProjects"`
	MaxAgeDays         *int                   `json:"maxAgeDays"`
	SnapshotProvenance *VisualProvenance      `json:"snapshotProvenance"`
}

type VisualComparison struct {
	Status     string        `json:"status"`
	Complete   *bool         `json:"complete"`
	Comparable *bool         `json:"comparable"`
	Reason     *string       `json:"reason"`
	Counts     *VisualCounts `json:"counts"`
}

type Visual struct {
	Status     string           `json:"status"`
	Scope      string           `json:"scope"`
	Reason     *string          `json:"reason"`
	Baseline   VisualBaseline   `json:"baseline"`
	Capture    VisualCapture    `json:"capture"`
	Comparison VisualComparison `json:"comparison"`
	Projects   []VisualProject  `json:"projects,omitempty"`
	Retention  *VisualRetention `json:"retention,omitempty"`
	Counts     *VisualCounts    `json:"counts"`
}

type TimingJob struct {
	ID              *int64   `json:"id"`
	Name            string   `json:"name"`
	Conclusion      string   `json:"conclusion"`
	DurationSeconds *float64 `json:"durationSeconds"`
	URL             string   `json:"url"`
}

type Timings struct {
	Status              string      `json:"status"`
	ElapsedSeconds      *float64    `json:"elapsedSeconds"`
	CompletedJobSeconds *float64    `json:"completedJobSeconds"`
	Reason              *string     `json:"reason"`
	Jobs                []TimingJob `json:"jobs"`
}

type Diagnostic struct {
	Severity string  `json:"severity"`
	Code     string  `json:"code"`
	Message  string  `json:"message"`
	CheckID  *string `json:"checkId"`
	URL      *string `json:"url"`
}

type DashboardLink struct {
	Label string `json:"label"`
	URL   string `json:"url"`
	Kind  string `json:"kind"`
}

type Producer struct {
	Producer string `json:"producer"`
	Label    string `json:"label"`
	Status   string `json:"status"`
}

func notApplicableNx(config *NxConfig) Nx {
	reason := "No task orchestrator report was configured for this report."
	executionReason := "No task orchestrator execution data was provided."
	cloudReason := "No remote task cache report was provided."
	if config != nil {
		if strings.TrimSpace(config.Reason) != "" {
			reason = config.Reason
		}
		if strings.TrimSpace(config.ExecutionReason) != "" {
			executionReason = config.ExecutionReason
		}
		if strings.TrimSpace(config.CloudReason) != "" {
			cloudReason = config.CloudReason
		}
	}
	return Nx{
		Status:          "not-applicable",
		Reason:          &reason,
		ExecutionMode:   "none",
		ExecutionReason: executionReason,
		Cloud:           NxCloud{State: "disabled", Reason: cloudReason, RunURL: ""},
		Aggregate: NxSummary{
			CacheHitRateDenominator: "cacheableObserved",
			TasksAvailable:          false,
		},
		Invocations:  []any{},
		SlowestTasks: []any{},
		FailedTasks:  []any{},
		ByProject:    []any{},
		ByTarget:     []any{},
		Timeline:     NxTimeline{Status: "unavailable", Reason: stringPtr("No task timestamps recorded.")},
		CriticalPath: NxCriticalPath{Status: "unavailable", Reason: stringPtr("No task graph recorded."), Basis: "", Path: []string{}},
		ResourceUsage: NxResourceUsage{
			Status: "unavailable", Mode: "none", Reason: stringPtr("No resource metrics recorded."), Source: "none",
		},
		Workers: NxWorkers{StopReason: ""},
		Credits: NxCredits{},
	}
}
