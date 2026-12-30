package screenshotreport

import (
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// AssembleOptions configures publishing one report into the Pages site tree.
type AssembleOptions struct {
	Site                      string
	Report                    string
	Output                    string
	Kind                      string
	PRNumber                  int
	MaxPRs                    int
	UpdatedAt                 time.Time
	RunURL                    string
	RetainVisual              bool
	RetireProjects            []string
	MaxRetainedProjects       int
	MaxRetainedAgeDays        int
	SnapshotUnavailableReason string
	Out                       io.Writer
}

type prReport struct {
	number int
	dir    string
	meta   ReportMeta
	at     time.Time
}

// AssembleSite copies an existing site snapshot, adds or replaces one report
// under nightly/ or pr/<number>/, prunes older PR reports, and rebuilds the
// root index page.
func AssembleSite(opts AssembleOptions) error {
	if err := validateAssembleOptions(opts); err != nil {
		return err
	}
	reportDir, err := filepath.Abs(opts.Report)
	if err != nil {
		return err
	}
	manifest, hasManifest, dashboard, err := loadAssembleReport(reportDir)
	if err != nil {
		return err
	}
	if _, _, _, err := retentionOptions(opts); err != nil {
		return err
	}
	outputDir, err := filepath.Abs(opts.Output)
	if err != nil {
		return err
	}
	siteDir, err := absOptional(opts.Site)
	if err != nil {
		return err
	}
	if siteDir != "" && samePath(siteDir, outputDir) {
		return errors.New("site and output directories must differ")
	}
	targetRel := reportTargetPath(opts)
	incomingOrder, hasIncomingOrder := orderFromDashboardMeta(dashboard)
	if !hasIncomingOrder {
		incomingOrder, hasIncomingOrder = orderFromProvenance(manifest.Current)
	}
	previousSiteTarget := ""
	if siteDir != "" {
		previousSiteTarget = filepath.Join(siteDir, targetRel)
	}
	existingOrder, hasExistingOrder := existingTargetOrder(previousSiteTarget)
	if hasIncomingOrder && hasExistingOrder && comparePublicationOrder(incomingOrder, existingOrder) < 0 {
		if err := prepareSiteOutput(outputDir, siteDir); err != nil {
			return err
		}
		if opts.Out != nil {
			fmt.Fprintf(
				opts.Out,
				"Preserved newer %s report (run %d attempt %d) instead of stale run %d attempt %d.\n",
				targetRel, existingOrder.runID, existingOrder.attempt, incomingOrder.runID, incomingOrder.attempt,
			)
		}
		return nil
	}
	if err := prepareSiteOutput(outputDir, siteDir); err != nil {
		return err
	}
	targetDir := filepath.Join(outputDir, targetRel)
	previousTarget := ""
	if siteDir != "" || targetDir != "" {
		previousTarget = filepath.Join(outputDir, targetRel)
	}
	stagingDir := targetDir + ".staging"
	if err := os.RemoveAll(stagingDir); err != nil {
		return err
	}
	if err := os.MkdirAll(stagingDir, 0o755); err != nil {
		return err
	}
	if err := copyTree(reportDir, stagingDir); err != nil {
		_ = os.RemoveAll(stagingDir)
		return err
	}
	mergedManifest := manifest
	mergedHasManifest := hasManifest
	if opts.Kind == "nightly" && opts.RetainVisual {
		mergedManifest, mergedHasManifest, err = applyVisualRetention(opts, stagingDir, previousTarget, manifest, hasManifest, dashboard)
		if err != nil {
			_ = os.RemoveAll(stagingDir)
			return err
		}
	} else {
		_ = os.Remove(filepath.Join(stagingDir, VisualStateFileName))
	}
	if err := os.RemoveAll(targetDir); err != nil {
		_ = os.RemoveAll(stagingDir)
		return err
	}
	if err := os.Rename(stagingDir, targetDir); err != nil {
		_ = os.RemoveAll(stagingDir)
		return err
	}
	if err := writeReportMeta(targetDir, reportMetaFor(opts, mergedManifest, mergedHasManifest, dashboard)); err != nil {
		return err
	}
	maxPRs := opts.MaxPRs
	if maxPRs <= 0 {
		maxPRs = DefaultMaxPRs
	}
	prs, err := prunePRReports(outputDir, maxPRs)
	if err != nil {
		return err
	}
	if err := renderRootIndex(outputDir, prs, maxPRs); err != nil {
		return err
	}
	if opts.Out != nil {
		fmt.Fprintf(
			opts.Out,
			"Assembled screenshot report site at %s (%s, %d PR report(s) retained).\n",
			outputDir,
			targetRel,
			len(prs),
		)
	}
	return nil
}

func validateAssembleOptions(opts AssembleOptions) error {
	if opts.Report == "" || opts.Output == "" {
		return errors.New("assemble requires report and output directories")
	}
	if opts.Kind != "nightly" && opts.Kind != "pr" {
		return errors.New("kind must be nightly or pr")
	}
	if opts.Kind == "pr" && opts.PRNumber <= 0 {
		return errors.New("pr report requires a positive PR number")
	}
	return nil
}

func loadAssembleReport(reportDir string) (Manifest, bool, *dashboardMeta, error) {
	manifestPath := filepath.Join(reportDir, ManifestFileName)
	manifest, hasManifest, err := loadOptionalManifest(manifestPath)
	if err != nil {
		return Manifest{}, false, nil, err
	}
	dashboard, hasDashboard, err := loadDashboardMeta(reportDir)
	if err != nil {
		return Manifest{}, false, nil, err
	}
	if !hasManifest && !hasDashboard {
		return Manifest{}, false, nil, errors.New("invalid report manifest: report directory must contain manifest.json or dashboard.json")
	}
	return manifest, hasManifest, dashboard, nil
}

func loadOptionalManifest(path string) (Manifest, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Manifest{}, false, nil
	}
	if err != nil {
		return Manifest{}, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return Manifest{}, false, errors.New("manifest.json must be a regular non-symlink file")
	}
	manifest, err := LoadManifest(path)
	if err != nil {
		return Manifest{}, false, fmt.Errorf("invalid report manifest: %w", err)
	}
	return manifest, true, nil
}

func prepareSiteOutput(outputDir, siteDir string) error {
	if err := os.RemoveAll(outputDir); err != nil {
		return err
	}
	if siteDir != "" {
		if err := copyExistingSite(siteDir, outputDir); err != nil {
			return err
		}
	}
	return os.MkdirAll(outputDir, 0o755)
}

func copyExistingSite(siteDir, outputDir string) error {
	info, err := os.Stat(siteDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return err
	}
	return copyTree(siteDir, outputDir)
}

func reportTargetPath(opts AssembleOptions) string {
	if opts.Kind == "pr" {
		return filepath.Join("pr", strconv.Itoa(opts.PRNumber))
	}
	return "nightly"
}

func replaceTargetReport(reportDir, targetDir string) error {
	if err := os.RemoveAll(targetDir); err != nil {
		return err
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return err
	}
	return copyTree(reportDir, targetDir)
}

func reportMetaFor(opts AssembleOptions, manifest Manifest, hasManifest bool, dashboard *dashboardMeta) ReportMeta {
	updatedAt := opts.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	meta := ReportMeta{
		Kind:           opts.Kind,
		UpdatedAt:      updatedAt.UTC().Format(time.RFC3339),
		RunURL:         opts.RunURL,
		HasScreenshots: hasManifest,
		Summary:        manifest.Summary,
		GeneratedAt:    manifest.GeneratedAt,
	}
	if opts.Kind == "pr" {
		meta.PRNumber = opts.PRNumber
	}
	if dashboard != nil {
		meta.Repository = dashboard.Repository
		meta.Title = dashboard.Title
		meta.CandidateSha = dashboard.CandidateSha
		meta.CandidateRef = dashboard.CandidateRef
		meta.Conclusion = dashboard.Conclusion
		meta.Status = dashboard.Status
		meta.RunAttempt = dashboard.RunAttempt
		meta.RunID = dashboard.RunID
		if meta.RunURL == "" {
			meta.RunURL = dashboard.RunURL
		}
		if dashboard.GeneratedAt != "" {
			meta.GeneratedAt = dashboard.GeneratedAt
		}
	}
	if manifest.Retention != nil {
		meta.RetentionStatus = manifest.Retention.Status
		meta.RetainedProjects = append([]string(nil), manifest.Retention.RetainedProjects...)
	}
	return meta
}

func samePath(left, right string) bool {
	if left == right {
		return true
	}
	leftInfo, leftErr := os.Stat(left)
	rightInfo, rightErr := os.Stat(right)
	return leftErr == nil && rightErr == nil && os.SameFile(leftInfo, rightInfo)
}

func prunePRReports(siteDir string, maxPRs int) ([]prReport, error) {
	prRoot := filepath.Join(siteDir, "pr")
	entries, err := os.ReadDir(prRoot)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	reports := make([]prReport, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		number, parseErr := strconv.Atoi(entry.Name())
		if parseErr != nil || number <= 0 {
			continue
		}
		dir := filepath.Join(prRoot, entry.Name())
		meta := loadReportMeta(dir)
		reports = append(reports, prReport{
			number: number,
			dir:    dir,
			meta:   meta,
			at:     meta.updatedTime(),
		})
	}
	sort.Slice(reports, func(left, right int) bool {
		if !reports[left].at.Equal(reports[right].at) {
			return reports[left].at.After(reports[right].at)
		}
		return reports[left].number > reports[right].number
	})
	for index := maxPRs; index < len(reports); index++ {
		if err := os.RemoveAll(reports[index].dir); err != nil {
			return nil, err
		}
	}
	if len(reports) > maxPRs {
		reports = reports[:maxPRs]
	}
	return reports, nil
}

func renderRootIndex(siteDir string, prs []prReport, maxPRs int) error {
	if err := writeSiteThemeAssets(siteDir); err != nil {
		return err
	}
	nightlyMeta, hasNightly := loadNightlyMeta(siteDir)
	if len(prs) > maxPRs {
		prs = prs[:maxPRs]
	}
	repository := resolveReportRepository(nightlyMeta, prs)
	pageTitle, heading, identityNote := rootIndexIdentity(repository)
	escapedTitle := html.EscapeString(pageTitle)
	escapedHeading := html.EscapeString(heading)

	var builder strings.Builder
	builder.WriteString(`<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <meta name="color-scheme" content="light dark" />
    <title>` + escapedTitle + `</title>
    <link rel="stylesheet" href="./` + reportThemeCSSFileName + `" />
    <script src="./` + reportThemeJSFileName + `"></script>
    <script>
      if (window.CiReportTheme) {
        window.CiReportTheme.applyStoredReportTheme();
      }
    </script>
    <style>
      :root { font-family: var(--report-font-sans); }
      * { box-sizing: border-box; }
      body {
        margin: 0 auto;
        max-width: 960px;
        padding: var(--report-space-6);
        background: var(--report-bg);
        color: var(--report-text);
        line-height: var(--report-line-height);
      }
      header {
        display: flex;
        flex-wrap: wrap;
        align-items: flex-start;
        justify-content: space-between;
        gap: var(--report-space-4);
        margin-bottom: var(--report-space-4);
      }
      .identity { min-width: 0; flex: 1 1 18rem; }
      .identity .eyebrow {
        margin: 0 0 var(--report-space-1);
        color: var(--report-primary);
        font-size: var(--report-font-size-xs);
        font-weight: 700;
        letter-spacing: 0.08em;
        text-transform: uppercase;
      }
      .identity-note {
        margin: var(--report-space-1) 0 0;
        color: var(--report-text-muted);
        font-size: var(--report-font-size-sm);
      }
      h1 {
        margin: 0;
        max-width: 100%;
        font-size: var(--report-font-size-xl);
        line-height: 1.15;
        letter-spacing: -0.02em;
        overflow-wrap: anywhere;
      }
      h2 { margin-top: 0; font-size: var(--report-font-size-lg); }
      section {
        margin: var(--report-space-4) 0;
        padding: var(--report-space-4) var(--report-space-5);
        border: var(--report-border-width) solid var(--report-border);
        border-radius: var(--report-radius-lg);
        background: var(--report-surface);
        box-shadow: var(--report-shadow-sm);
      }
      a { color: var(--report-primary); font-weight: 600; }
      .empty { color: var(--report-text-muted); }
      .report-cards {
        display: grid;
        gap: var(--report-space-3);
        margin: 0;
        padding: 0;
        list-style: none;
      }
      .report-cards > li { margin: 0; }
      .report-card {
        display: grid;
        gap: var(--report-space-2);
        min-width: 0;
        padding: var(--report-space-4);
        border: var(--report-border-width) solid var(--report-border);
        border-radius: var(--report-radius-md);
        background: var(--report-surface-variant);
      }
      .report-card__header {
        display: flex;
        flex-wrap: wrap;
        align-items: flex-start;
        justify-content: space-between;
        gap: var(--report-space-2);
      }
      .report-card__header h3 {
        margin: 0;
        min-width: 0;
        font-size: var(--report-font-size-base);
        line-height: 1.3;
        overflow-wrap: anywhere;
      }
      .report-card__header h3 a { text-decoration: none; }
      .report-card__header h3 a:hover,
      .report-card__header h3 a:focus-visible { text-decoration: underline; }
      .status-pill {
        display: inline-flex;
        align-items: center;
        padding: 0.15rem 0.55rem;
        border: var(--report-border-width) solid var(--report-border);
        border-radius: var(--report-radius-pill);
        font-size: var(--report-font-size-xs);
        font-weight: 700;
        line-height: 1.3;
        white-space: nowrap;
      }
      .status-success {
        border-color: var(--report-status-new-border);
        background: var(--report-status-new-bg);
        color: var(--report-status-new-fg);
      }
      .status-failure {
        border-color: var(--report-status-changed-border);
        background: var(--report-status-changed-bg);
        color: var(--report-status-changed-fg);
      }
      .status-neutral,
      .status-unknown {
        border-color: var(--report-status-unchanged-border);
        background: var(--report-status-unchanged-bg);
        color: var(--report-status-unchanged-fg);
      }
      .report-card__meta {
        display: flex;
        flex-wrap: wrap;
        align-items: baseline;
        gap: var(--report-space-2) var(--report-space-4);
        min-width: 0;
      }
      .meta-item {
        display: inline-flex;
        flex-wrap: wrap;
        align-items: baseline;
        gap: 0.3rem;
        min-width: 0;
        color: var(--report-text-muted);
        font-size: var(--report-font-size-sm);
        overflow-wrap: anywhere;
      }
      .meta-label {
        color: var(--report-text-muted);
        font-size: var(--report-font-size-xs);
        font-weight: 700;
        letter-spacing: 0.04em;
        text-transform: uppercase;
      }
      .meta-item code {
        color: var(--report-text);
        font-family: var(--report-font-mono);
        font-size: var(--report-font-size-xs);
        overflow-wrap: anywhere;
      }
      .meta-details {
        min-width: 0;
        color: var(--report-text-muted);
        font-size: var(--report-font-size-xs);
      }
      .meta-details summary { color: var(--report-primary); cursor: pointer; }
      .meta-details code {
        display: block;
        margin-top: 0.2rem;
        padding: 0.15rem 0.3rem;
        border-radius: var(--report-radius-sm);
        background: var(--report-surface);
        color: var(--report-text);
        font-family: var(--report-font-mono);
        overflow-wrap: anywhere;
        user-select: all;
      }
      .report-card__links {
        display: flex;
        flex-wrap: wrap;
        gap: var(--report-space-3);
        margin-top: var(--report-space-1);
      }
      .theme-picker {
        display: flex;
        flex-direction: column;
        gap: var(--report-space-1);
        min-width: 0;
        margin: 0;
        padding: var(--report-space-2);
        border: var(--report-border-width) solid var(--report-border);
        border-radius: var(--report-radius-md);
        background: var(--report-surface);
      }
      .theme-picker legend {
        padding: 0;
        color: var(--report-text-muted);
        font-size: var(--report-font-size-xs);
        font-weight: 700;
        letter-spacing: 0.04em;
        text-transform: uppercase;
      }
      .theme-options { display: flex; flex-wrap: wrap; gap: var(--report-space-1); }
      .theme-option {
        padding: 0.4rem 0.75rem;
        border: var(--report-border-width) solid var(--report-border);
        border-radius: var(--report-radius-sm);
        background: var(--report-surface-variant);
        color: var(--report-text);
        font-size: var(--report-font-size-sm);
        font-weight: 600;
        line-height: 1.25;
        cursor: pointer;
      }
      .theme-option.is-active,
      .theme-option[aria-pressed='true'] {
        border-color: var(--report-primary);
        background: var(--report-primary);
        color: var(--report-primary-contrast);
      }
      :where(a, button, summary):focus-visible {
        outline: var(--report-focus-width) solid var(--report-focus);
        outline-offset: 2px;
      }
      @media (max-width: 600px) {
        body { padding: var(--report-space-4); }
        header { flex-direction: column; }
        .theme-picker { width: 100%; }
        section { padding: var(--report-space-3); }
        .report-card { padding: var(--report-space-3); }
      }
    </style>
  </head>
  <body>
    <header>
      <div class="identity">
        <p class="eyebrow">CI Report</p>
        <h1>` + escapedHeading + `</h1>
        <p class="identity-note">` + html.EscapeString(identityNote) + `</p>
      </div>
      <fieldset class="theme-picker" aria-labelledby="report-theme-label">
        <legend id="report-theme-label">Report theme</legend>
        <div class="theme-options">
          <button type="button" class="theme-option" data-report-theme-option="system" aria-pressed="true">System</button>
          <button type="button" class="theme-option" data-report-theme-option="light" aria-pressed="false">Light</button>
          <button type="button" class="theme-option" data-report-theme-option="dark" aria-pressed="false">Dark</button>
        </div>
      </fieldset>
    </header>
`)
	writeNightlyReportSection(&builder, nightlyMeta, hasNightly)
	writePRReportSection(&builder, prs, maxPRs, hasNightly)
	builder.WriteString(`    </section>
    <script>
      if (window.CiReportTheme) {
        window.CiReportTheme.initReportTheme();
      }
    </script>
  </body>
</html>
`)
	return os.WriteFile(filepath.Join(siteDir, indexFileName), []byte(builder.String()), 0o644)
}

func loadNightlyMeta(siteDir string) (ReportMeta, bool) {
	nightlyDir := filepath.Join(siteDir, "nightly")
	info, err := os.Stat(nightlyDir)
	if err != nil || !info.IsDir() {
		return ReportMeta{}, false
	}
	return loadReportMeta(nightlyDir), true
}

func resolveReportRepository(nightlyMeta ReportMeta, prs []prReport) string {
	if repository := strings.TrimSpace(nightlyMeta.Repository); repository != "" {
		return repository
	}
	for _, report := range prs {
		if candidate := strings.TrimSpace(report.meta.Repository); candidate != "" {
			return candidate
		}
	}
	return ""
}

func rootIndexIdentity(repository string) (pageTitle, heading, identityNote string) {
	if repository == "" {
		return "CI Report Dashboard", "CI Report Dashboard", "Repository identity unavailable in report metadata"
	}
	return repository + " · CI Report", repository, "CI reports for this repository"
}

func reportCardTitle(kind string, number int, meta ReportMeta) string {
	title := strings.TrimSpace(meta.Title)
	if kind == "nightly" {
		if title != "" {
			return "Nightly CI dashboard — " + title
		}
		if meta.HasScreenshots {
			return "Nightly screenshot gallery"
		}
		return "Nightly report"
	}
	if title != "" {
		return fmt.Sprintf("PR #%d — %s", number, title)
	}
	if meta.HasScreenshots || (meta.Status == "" && meta.Conclusion == "") {
		return fmt.Sprintf("PR #%d screenshot gallery", number)
	}
	return fmt.Sprintf("PR #%d report", number)
}

func reportStatusPill(meta ReportMeta) (string, string) {
	value := strings.TrimSpace(meta.Conclusion)
	if value == "" {
		value = strings.TrimSpace(meta.Status)
	}
	if value == "" {
		return "Status not recorded", "status-unknown"
	}
	switch strings.ToLower(value) {
	case "success":
		return value, "status-success"
	case "failure", "failed", "cancelled", "error", "timed_out":
		return value, "status-failure"
	case "skipped", "neutral":
		return value, "status-neutral"
	default:
		return value, "status-unknown"
	}
}

func humanTimestampUTC(value string) (string, bool) {
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(value))
	if err != nil {
		return "", false
	}
	return parsed.UTC().Format("Jan 2, 2006, 15:04 UTC"), true
}

func writeTimestampItem(builder *strings.Builder, label, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	if display, ok := humanTimestampUTC(value); ok {
		fmt.Fprintf(
			builder,
			"        <span class=\"meta-item\"><span class=\"meta-label\">%s</span> <time datetime=\"%s\" title=\"%s\">%s</time></span>\n",
			html.EscapeString(label),
			html.EscapeString(value),
			html.EscapeString(value),
			html.EscapeString(display),
		)
		return
	}
	fmt.Fprintf(
		builder,
		"        <span class=\"meta-item\"><span class=\"meta-label\">%s</span> <span>%s</span></span>\n",
		html.EscapeString(label),
		html.EscapeString(value),
	)
}

func writeReportCard(builder *strings.Builder, href, title string, meta ReportMeta) {
	escapedHref := html.EscapeString(href)
	statusText, statusClass := reportStatusPill(meta)
	builder.WriteString("      <article class=\"report-card\">\n")
	builder.WriteString("        <header class=\"report-card__header\">\n")
	fmt.Fprintf(builder, "          <h3><a href=\"%s\">%s</a></h3>\n", escapedHref, html.EscapeString(title))
	fmt.Fprintf(
		builder,
		"          <span class=\"status-pill %s\">%s</span>\n",
		statusClass,
		html.EscapeString(statusText),
	)
	builder.WriteString("        </header>\n")
	builder.WriteString("        <div class=\"report-card__meta\">\n")
	writeReportCardCandidate(builder, meta.CandidateSha)
	writeReportCardRef(builder, meta.CandidateRef)
	writeReportCardAttempt(builder, meta.RunAttempt)
	writeTimestampItem(builder, "Updated", meta.UpdatedAt)
	if meta.GeneratedAt != "" && meta.GeneratedAt != meta.UpdatedAt {
		writeTimestampItem(builder, "Generated", meta.GeneratedAt)
	}
	writeReportCardScreenshots(builder, meta)
	writeReportCardRetention(builder, meta)
	builder.WriteString("        </div>\n")
	writeReportCardFooter(builder, escapedHref, meta)
}

func writeReportCardCandidate(builder *strings.Builder, candidateSha string) {
	candidateSha = strings.TrimSpace(candidateSha)
	if candidateSha == "" {
		return
	}
	short := candidateSha
	if len([]rune(short)) > 12 {
		short = string([]rune(short)[:12])
	}
	fmt.Fprintf(
		builder,
		"        <span class=\"meta-item\"><span class=\"meta-label\">Candidate</span> <code title=\"%s\">%s</code></span>\n",
		html.EscapeString(candidateSha),
		html.EscapeString(short),
	)
	if short == candidateSha {
		return
	}
	fmt.Fprintf(
		builder,
		"        <details class=\"meta-details\"><summary>Full candidate SHA</summary><code>%s</code></details>\n",
		html.EscapeString(candidateSha),
	)
}

func writeReportCardRef(builder *strings.Builder, candidateRef string) {
	ref := strings.TrimSpace(candidateRef)
	if ref == "" {
		return
	}
	fmt.Fprintf(
		builder,
		"        <span class=\"meta-item\"><span class=\"meta-label\">Ref</span> <code>%s</code></span>\n",
		html.EscapeString(ref),
	)
}

func writeReportCardAttempt(builder *strings.Builder, attempt int) {
	if attempt <= 0 {
		return
	}
	fmt.Fprintf(
		builder,
		"        <span class=\"meta-item\"><span class=\"meta-label\">Attempt</span> %d</span>\n",
		attempt,
	)
}

func writeReportCardScreenshots(builder *strings.Builder, meta ReportMeta) {
	if meta.HasScreenshots {
		notCompared := ""
		if meta.Summary.NotCompared > 0 {
			notCompared = fmt.Sprintf(" · %d not compared", meta.Summary.NotCompared)
		}
		fmt.Fprintf(
			builder,
			"        <span class=\"meta-item\"><span class=\"meta-label\">Screenshots</span> %d changed · %d new · %d removed · %d unchanged%s · %d total</span>\n",
			meta.Summary.Changed,
			meta.Summary.New,
			meta.Summary.Removed,
			meta.Summary.Unchanged,
			notCompared,
			meta.Summary.Total,
		)
		return
	}
	if meta.Title != "" || meta.Status != "" || meta.Conclusion != "" {
		builder.WriteString("        <span class=\"meta-item\"><span class=\"meta-label\">Screenshots</span> unavailable</span>\n")
	}
}

func writeReportCardRetention(builder *strings.Builder, meta ReportMeta) {
	if len(meta.RetainedProjects) > 0 {
		fmt.Fprintf(
			builder,
			"        <span class=\"meta-item\"><span class=\"meta-label\">Retained visual evidence</span> %s</span>\n",
			html.EscapeString(strings.Join(meta.RetainedProjects, ", ")),
		)
	}
	if meta.RetentionStatus == RetentionStatusUnavailable {
		builder.WriteString("        <span class=\"meta-item\"><span class=\"meta-label\">Retained visual evidence</span> unavailable</span>\n")
	}
}

func writeReportCardFooter(builder *strings.Builder, escapedHref string, meta ReportMeta) {
	builder.WriteString("        <footer class=\"report-card__links\">\n")
	fmt.Fprintf(builder, "          <a href=\"%s\">Open report</a>\n", escapedHref)
	runURL := strings.TrimSpace(meta.RunURL)
	if runURL != "" {
		runLabel := "Workflow run"
		if meta.RunID > 0 {
			runLabel = fmt.Sprintf("Workflow run #%d", meta.RunID)
		}
		fmt.Fprintf(
			builder,
			"          <a href=\"%s\" target=\"_blank\" rel=\"noopener noreferrer\">%s</a>\n",
			html.EscapeString(runURL),
			html.EscapeString(runLabel),
		)
	}
	builder.WriteString("        </footer>\n")
	builder.WriteString("      </article>\n")
}

func writeNightlyReportSection(builder *strings.Builder, meta ReportMeta, hasNightly bool) {
	builder.WriteString("    <section>\n      <h2>Latest nightly report</h2>\n")
	if !hasNightly {
		builder.WriteString("      <p class=\"empty\">No nightly report has been published yet.</p>\n")
	} else {
		writeReportCard(builder, "nightly/", reportCardTitle("nightly", 0, meta), meta)
	}
	builder.WriteString("    </section>\n")
}

func writePRReportSection(builder *strings.Builder, prs []prReport, maxPRs int, hasNightly bool) {
	builder.WriteString("    <section>\n      <h2>Recent pull request reports (last ")
	builder.WriteString(strconv.Itoa(maxPRs))
	builder.WriteString(")</h2>\n")
	if len(prs) == 0 {
		writeEmptyPRSection(builder, hasNightly)
	} else {
		writePRReportCards(builder, prs)
	}
	builder.WriteString("    </section>\n")
}

func writeEmptyPRSection(builder *strings.Builder, hasNightly bool) {
	builder.WriteString("      <p class=\"empty\">No pull request reports have been published yet.")
	if hasNightly {
		builder.WriteString(" Open the <a href=\"nightly/\">latest nightly report</a>.")
	} else {
		builder.WriteString(" Published pull request reports will appear here after they are assembled.")
	}
	builder.WriteString("</p>\n")
}

func writePRReportCards(builder *strings.Builder, prs []prReport) {
	builder.WriteString("      <ul class=\"report-cards\">\n")
	for _, report := range prs {
		builder.WriteString("        <li>\n")
		writeReportCard(
			builder,
			fmt.Sprintf("pr/%d/", report.number),
			reportCardTitle("pr", report.number, report.meta),
			report.meta,
		)
		builder.WriteString("        </li>\n")
	}
	builder.WriteString("      </ul>\n")
}

const indexFileName = "index.html"
