import type {
  CaptureScope,
  CaptureStatus,
  ComparisonStatus,
  ScreenshotBaseline,
  ScreenshotManifest,
  ScreenshotProjectVisual,
  ScreenshotRetention,
  ScreenshotRunProvenance,
} from './manifest';

export type NoticeTone = 'info' | 'warning' | 'error';

export interface ReportNotice {
  tone: NoticeTone;
  title: string;
  body: string;
}

export interface ProjectEvidenceOverview {
  state: 'current' | 'retained' | 'unavailable';
  label: string;
  run: ScreenshotRunProvenance | null;
  reason: string | null;
  refreshed: string | null;
}

export interface ProjectOverview {
  app: string;
  captureStatus: CaptureStatus;
  captureStatusLabel: string;
  captureScope: CaptureScope;
  captureScopeLabel: string;
  captureCompleteLabel: string;
  captureReason: string | null;
  captureRun: ScreenshotRunProvenance | null;
  evidence: ProjectEvidenceOverview | null;
  baselineLabel: string | null;
  baselineStatus: string | null;
  baselineReason: string | null;
  baselineRun: ScreenshotRunProvenance | null;
  baselineWorkflow: string | null;
  baselineArtifact: string | null;
}

export interface RetentionOverview {
  status: string;
  label: string;
  reason: string | null;
  retainedProjects: string[];
  retiredProjects: Array<{ app: string; retiredAt: string; reason: string | null }>;
  expiredProjects: string[];
  prunedProjects: string[];
  snapshotRun: ScreenshotRunProvenance | null;
}

export interface ReportOverview {
  captureStatus: CaptureStatus;
  captureStatusLabel: string;
  captureScope: CaptureScope;
  captureScopeLabel: string;
  captureCompleteLabel: string;
  comparisonStatus: ComparisonStatus;
  comparisonStatusLabel: string;
  comparisonCompleteLabel: string;
  currentRun: ScreenshotRunProvenance | null;
  baselineRun: ScreenshotRunProvenance | null;
  baselineLabel: string | null;
  projects: ProjectOverview[];
  retention: RetentionOverview | null;
  notices: ReportNotice[];
}

const CAPTURE_STATUS_LABELS: Record<CaptureStatus, string> = {
  succeeded: 'Succeeded',
  failed: 'Failed',
  partial: 'Partial',
  'not-run': 'Not run',
  'not-affected': 'Not affected',
  unknown: 'Unknown',
};

const RETENTION_STATUS_LABELS: Record<string, string> = {
  applied: 'Retained evidence applied',
  none: 'No retained evidence',
  unavailable: 'Retained evidence unavailable',
};

const COMPARISON_STATUS_LABELS: Record<ComparisonStatus, string> = {
  compared: 'Compared',
  'awaiting-baseline': 'Awaiting baseline',
  unavailable: 'Unavailable',
  failed: 'Failed',
  'not-run': 'Not run',
  unknown: 'Unknown',
};

const CAPTURE_SCOPE_LABELS: Record<CaptureScope, string> = {
  full: 'Full capture',
  affected: 'Affected apps only (PR scope)',
  unknown: 'Unknown',
};

const COMPARISON_NOTICES: Partial<Record<ComparisonStatus, ReportNotice>> = {
  'awaiting-baseline': {
    tone: 'warning',
    title: 'Awaiting baseline',
    body: 'No successful baseline was found yet. New screenshots are not regressions.',
  },
  unavailable: {
    tone: 'warning',
    title: 'Comparison unavailable',
    body: 'The baseline artifact was unavailable, so screenshot differences were not compared.',
  },
  failed: {
    tone: 'error',
    title: 'Comparison failed',
    body: 'Screenshot comparison could not complete for this run.',
  },
  'not-run': {
    tone: 'info',
    title: 'Comparison not run',
    body: 'Screenshot comparison did not run for this report.',
  },
};

function baselineLabelFor(manifest: ScreenshotManifest): string | null {
  return baselineLabelForBaseline(manifest.baseline);
}

function resolveComparisonStatus(
  manifest: ScreenshotManifest,
  baselineLabel: string | null,
): ComparisonStatus {
  if (manifest.comparison?.status) return manifest.comparison.status;
  if (!baselineLabel || /none|no baseline|missing/i.test(baselineLabel)) {
    return 'awaiting-baseline';
  }
  return 'unknown';
}

function captureNotices(
  manifest: ScreenshotManifest,
  captureStatus: CaptureStatus,
): ReportNotice[] {
  const notices: ReportNotice[] = [];
  if (captureStatus === 'failed' && manifest.entries.length > 0) {
    notices.push({
      tone: 'error',
      title: 'Capture failed',
      body: 'The capture job reported a failure; only the screenshots that were produced are listed.',
    });
  }
  if (captureStatus === 'partial' || manifest.capture?.complete === false) {
    notices.push({
      tone: 'warning',
      title: 'Incomplete capture',
      body: 'Some expected screenshots were not captured or failed; this report is partial.',
    });
  }
  if (manifest.capture?.scope === 'affected') {
    notices.push({
      tone: 'info',
      title: 'Affected apps only',
      body: 'This run covers affected apps only and does not claim full app coverage.',
    });
  }
  return notices;
}

function comparisonNotices(
  manifest: ScreenshotManifest,
  comparisonStatus: ComparisonStatus,
): ReportNotice[] {
  const notices: ReportNotice[] = [];
  const notice = COMPARISON_NOTICES[comparisonStatus];
  if (notice) notices.push(notice);
  if (comparisonStatus !== 'compared' && manifest.comparison?.complete === false) {
    notices.push({
      tone: 'info',
      title: 'Incomplete comparison',
      body: 'Comparison completeness is reported separately from capture completeness.',
    });
  }
  if (manifest.entries.some((entry) => entry.status === 'not-compared')) {
    notices.push({
      tone: 'warning',
      title: 'Some screenshots were not compared',
      body: 'Current screenshots without a compatible baseline remain available as current-only evidence and are not counted as unchanged or new.',
    });
  }
  return notices;
}

export function captureStatusLabel(status: CaptureStatus): string {
  return CAPTURE_STATUS_LABELS[status];
}

function baselineLabelForBaseline(baseline: ScreenshotBaseline | undefined): string | null {
  const label = baseline?.label?.trim();
  return label || null;
}

export function resolveProjectOverview(project: ScreenshotProjectVisual): ProjectOverview {
  const capture = project.capture;
  const evidence = project.evidence
    ? {
        state: (project.evidence.retained ? 'retained' : 'current') as 'current' | 'retained',
        label: project.evidence.retained ? 'Retained evidence' : 'Captured in this run',
        run: project.evidence.run ?? capture.run ?? null,
        reason: project.evidence.reason ?? null,
        refreshed: project.evidence.refreshed ?? null,
      }
    : null;
  const baseline = project.baseline;
  return {
    app: project.app,
    captureStatus: capture.status,
    captureStatusLabel: captureStatusLabel(capture.status),
    captureScope: capture.scope ?? 'unknown',
    captureScopeLabel: CAPTURE_SCOPE_LABELS[capture.scope ?? 'unknown'],
    captureCompleteLabel: completenessLabel(capture.complete),
    captureReason: capture.reason ?? null,
    captureRun: capture.run ?? null,
    evidence,
    baselineLabel: baseline?.label ?? null,
    baselineStatus: baseline ? baselineDisplayStatus(baseline) : null,
    baselineReason: baseline?.reason ?? null,
    baselineRun: baseline?.run ?? null,
    baselineWorkflow: baseline?.workflow ?? null,
    baselineArtifact: baseline
      ? [baseline.artifactName, baseline.artifactId ? `#${baseline.artifactId}` : null]
          .filter(Boolean)
          .join(' ') || null
      : null,
  };
}

function baselineDisplayStatus(baseline: { status?: string; label?: string }): string {
  if (baseline.status) return baseline.status;
  const label = baseline.label ?? '';
  if (/^none\b/i.test(label)) return 'awaiting-baseline';
  if (/^unavailable\b/i.test(label)) return 'unavailable';
  return 'available';
}

function resolveRetentionOverview(retention: ScreenshotRetention): RetentionOverview {
  return {
    status: retention.status,
    label: RETENTION_STATUS_LABELS[retention.status] ?? retention.status,
    reason: retention.reason ?? null,
    retainedProjects: [...(retention.retainedProjects ?? [])],
    retiredProjects: (retention.retiredProjects ?? []).map((project) => ({
      app: project.app,
      retiredAt: project.retiredAt,
      reason: project.reason ?? null,
    })),
    expiredProjects: [...(retention.expiredProjects ?? [])],
    prunedProjects: [...(retention.prunedProjects ?? [])],
    snapshotRun: retention.snapshotRun ?? null,
  };
}

function retentionNotices(
  manifest: ScreenshotManifest,
  projects: ProjectOverview[],
  retention: RetentionOverview | null,
): ReportNotice[] {
  const notices: ReportNotice[] = [];
  if (retention?.status === 'unavailable') {
    notices.push({
      tone: 'warning',
      title: 'Retained visual evidence unavailable',
      body:
        'The latest trusted snapshot could not be verified for retention; only validated current-run evidence is shown.' +
        (retention.reason ? ` Reason: ${retention.reason}.` : ''),
    });
  }
  const retained = projects.filter((project) => project.evidence?.state === 'retained');
  if (retained.length > 0) {
    notices.push({
      tone: 'info',
      title: 'Retained visual evidence',
      body: `Showing retained screenshots for ${retained.map((project) => project.app).join(', ')}. Their original capture and baseline provenance is preserved and they are not attributed to the latest CI run.`,
    });
  }
  return notices;
}

function emptyReportNotice(
  manifest: ScreenshotManifest,
  captureStatus: CaptureStatus,
): ReportNotice | null {
  if (manifest.entries.length > 0) return null;
  if (captureStatus === 'failed') {
    return {
      tone: 'error',
      title: 'Capture failed',
      body: 'The capture job failed and produced zero screenshots.',
    };
  }
  return {
    tone: 'info',
    title: 'No screenshot entries',
    body:
      captureStatus === 'not-run'
        ? 'Capture was not run for this report.'
        : 'This report contains zero screenshot entries; capture outcome is unknown unless metadata says otherwise.',
  };
}

export function resolveReportOverview(manifest: ScreenshotManifest): ReportOverview {
  const baselineLabel = baselineLabelFor(manifest);
  const captureStatus = manifest.capture?.status ?? 'unknown';
  const captureScope = manifest.capture?.scope ?? 'unknown';
  const comparisonStatus = resolveComparisonStatus(manifest, baselineLabel);
  const projects = (manifest.projects ?? []).map(resolveProjectOverview);
  const retention = manifest.retention ? resolveRetentionOverview(manifest.retention) : null;
  const notices = [
    ...captureNotices(manifest, captureStatus),
    ...comparisonNotices(manifest, comparisonStatus),
    ...retentionNotices(manifest, projects, retention),
    emptyReportNotice(manifest, captureStatus),
  ].filter((notice): notice is ReportNotice => notice !== null);

  return {
    captureStatus,
    captureStatusLabel: CAPTURE_STATUS_LABELS[captureStatus],
    captureScope,
    captureScopeLabel: CAPTURE_SCOPE_LABELS[captureScope],
    captureCompleteLabel: completenessLabel(manifest.capture?.complete),
    comparisonStatus,
    comparisonStatusLabel: COMPARISON_STATUS_LABELS[comparisonStatus],
    comparisonCompleteLabel: completenessLabel(manifest.comparison?.complete),
    currentRun: manifest.current ?? manifest.capture?.run ?? manifest.comparison?.run ?? null,
    baselineRun: manifest.baseline?.run ?? null,
    baselineLabel,
    projects,
    retention,
    notices,
  };
}

export function completenessLabel(value: boolean | undefined): string {
  if (value === true) return 'Complete';
  if (value === false) return 'Incomplete';
  return 'Unknown';
}

export function safeRunUrl(value: string | undefined): string | null {
  if (!value) return null;
  try {
    const url = new URL(value);
    if (url.protocol !== 'https:' && url.protocol !== 'http:') return null;
    return value;
  } catch {
    return null;
  }
}

export function displayRunValue(value: string | number | undefined): string {
  if (value === undefined || value === null || value === '') return 'Unknown';
  return String(value);
}
