import type {
  DashboardCoverageGroup,
  DashboardReport,
  DashboardTestRecord,
} from './dashboard-report';
import {
  formatCount,
  formatDuration,
  formatPercent,
  isFailureStatus,
  statusLabel,
} from './dashboard-format';

export type SummaryTone = 'neutral' | 'success' | 'failure' | 'warning';

export interface SummaryGate {
  status: string;
  statusLabel: string;
  tone: SummaryTone;
  authoritative: boolean;
  required: boolean;
  totalRequired: number;
  passed: number;
  failed: number;
  cancelled: number;
  skipped: number;
  unknown: number;
  value: string;
  detail: string;
}

export interface SummaryReporting {
  status: string;
  value: string;
  tone: SummaryTone;
  detail: string;
}

export interface SummaryDuration {
  available: boolean;
  seconds: number | null;
  value: string;
  detail: string;
}

export interface SummaryTests {
  availability: 'available' | 'partial' | 'unavailable';
  tone: SummaryTone;
  value: string;
  detail: string;
}

export interface SummaryVisual {
  availability: 'comparable' | 'unavailable' | 'not-applicable';
  tone: SummaryTone;
  value: string;
  detail: string;
}

export interface CoverageMeterData {
  label: string;
  percent: number | null;
  percentLabel: string;
  detail: string;
}

export interface CoverageGroupSummary {
  id: string;
  label: string;
  statusLabel: string;
  reason: string | null;
  line: CoverageMeterData | null;
  branch: CoverageMeterData | null;
}

export interface SummaryCoverage {
  status: string;
  statusLabel: string;
  value: string;
  detail: string;
  groups: CoverageGroupSummary[];
}

export interface DashboardSummary {
  gate: SummaryGate;
  reporting: SummaryReporting;
  duration: SummaryDuration;
  tests: SummaryTests;
  visual: SummaryVisual;
  coverage: SummaryCoverage;
}

export function areVisualCountsComparable(report: DashboardReport): boolean {
  const visual = report.visual;
  return (
    visual.baseline.status === 'valid' &&
    visual.comparison.status === 'compared' &&
    visual.comparison.comparable === true &&
    visual.comparison.counts !== null
  );
}

function gateTone(status: string): SummaryTone {
  if (status === 'success') return 'success';
  if (status === 'failure' || status === 'failed' || status === 'cancelled') return 'failure';
  if (status === 'skipped' || status === 'not-run') return 'neutral';
  return 'warning';
}

function emptyGateSummary(gate: DashboardReport['gate'], tone: SummaryTone): SummaryGate {
  return {
    status: gate.status,
    statusLabel: statusLabel(gate.status),
    tone,
    authoritative: gate.authoritative,
    required: gate.required,
    totalRequired: 0,
    passed: 0,
    failed: 0,
    cancelled: 0,
    skipped: 0,
    unknown: 0,
    value: 'Unavailable',
    detail: gate.authoritative
      ? 'No required gate dependency outcomes were recorded; no zero or success result is inferred.'
      : 'No authoritative required gate outcomes were recorded; no zero or success result is inferred.',
  };
}

function summarizeGate(report: DashboardReport): SummaryGate {
  const gate = report.gate;
  const results = gate.results.filter((result) => result.required);
  const count = (predicate: (status: string) => boolean): number =>
    results.filter((result) => predicate(result.status)).length;
  const passed = count((status) => status === 'success' || status === 'passed');
  const failed = count((status) => ['failure', 'failed', 'error'].includes(status));
  const cancelled = count((status) => status === 'cancelled');
  const skipped = count((status) => status === 'skipped');
  const unknown = results.length - passed - failed - cancelled - skipped;
  const tone = gateTone(gate.status);
  if (results.length === 0) {
    return emptyGateSummary(gate, tone);
  }
  const details = [
    `${formatCount(results.length)} required outcome${results.length === 1 ? '' : 's'}`,
  ];
  if (failed > 0) details.push(`${formatCount(failed)} failed`);
  if (cancelled > 0) details.push(`${formatCount(cancelled)} cancelled`);
  if (skipped > 0) details.push(`${formatCount(skipped)} skipped`);
  if (unknown > 0) details.push(`${formatCount(unknown)} unknown/unavailable`);
  if (!gate.authoritative) details.push('gate not authoritative');
  if (gate.failedJobs.length > 0) details.push(`Failed jobs: ${gate.failedJobs.join(', ')}`);
  return {
    status: gate.status,
    statusLabel: statusLabel(gate.status),
    tone,
    authoritative: gate.authoritative,
    required: gate.required,
    totalRequired: results.length,
    passed,
    failed,
    cancelled,
    skipped,
    unknown,
    value: `${formatCount(passed)} of ${formatCount(results.length)} required passed`,
    detail: details.join(' · '),
  };
}

function summarizeReporting(report: DashboardReport): SummaryReporting {
  const status = report.reportingStatus || 'unknown';
  return {
    status,
    value: statusLabel(status),
    tone: status === 'complete' ? 'neutral' : 'warning',
    detail: 'Report completeness only — it does not establish CI success.',
  };
}

function measuredDuration(value: number | null | undefined): number | null {
  if (typeof value === 'number' && Number.isFinite(value)) return value;
  return null;
}

function summarizeDuration(report: DashboardReport): SummaryDuration {
  const runElapsed = report.run.elapsedSeconds;
  const timingElapsed = report.timings.elapsedSeconds;
  const seconds = measuredDuration(runElapsed) ?? measuredDuration(timingElapsed);
  if (seconds === null) {
    return {
      available: false,
      seconds: null,
      value: 'Unavailable',
      detail: report.timings.reason
        ? `No measured duration was recorded (${report.timings.reason}).`
        : 'No measured duration was recorded; not treated as zero.',
    };
  }
  const detail =
    typeof runElapsed === 'number'
      ? 'Measured workflow run elapsed duration.'
      : 'Measured timing evidence (run elapsed duration unavailable).';
  return {
    available: true,
    seconds,
    value: formatDuration(seconds),
    detail,
  };
}

function hasCompleteTestCounts(test: DashboardTestRecord): boolean {
  return [test.total, test.passed, test.failed, test.skipped].every(
    (value) => typeof value === 'number' && Number.isFinite(value) && value >= 0,
  );
}

function testSummaryTone(
  anyFailureStatus: boolean,
  failed: number,
  incompleteCount: number,
): SummaryTone {
  if (anyFailureStatus || failed > 0) return 'failure';
  if (incompleteCount > 0) return 'warning';
  return 'success';
}

function summarizeTests(tests: readonly DashboardTestRecord[]): SummaryTests {
  if (tests.length === 0) {
    return {
      availability: 'unavailable',
      tone: 'neutral',
      value: 'No test records',
      detail: 'No structured test results were published; counts are unavailable, not zero.',
    };
  }
  const complete = tests.filter(hasCompleteTestCounts);
  const incompleteCount = tests.length - complete.length;
  const anyFailureStatus = tests.some((test) => isFailureStatus(test.status));
  if (complete.length === 0) {
    return {
      availability: 'unavailable',
      tone: anyFailureStatus ? 'failure' : 'neutral',
      value: 'Unavailable',
      detail: `${tests.length} test suite${tests.length === 1 ? '' : 's'} published without complete counts; missing counts are not zero.`,
    };
  }
  const sum = (field: 'total' | 'passed' | 'failed' | 'skipped'): number =>
    complete.reduce((accumulator, test) => accumulator + (test[field] ?? 0), 0);
  const total = sum('total');
  const passed = sum('passed');
  const failed = sum('failed');
  const skipped = sum('skipped');
  const tone = testSummaryTone(anyFailureStatus, failed, incompleteCount);
  return {
    availability: incompleteCount > 0 ? 'partial' : 'available',
    tone,
    value: `${formatCount(passed)} of ${formatCount(total)} tests passed`,
    detail: [
      `${formatCount(failed)} failed`,
      `${formatCount(skipped)} skipped`,
      `${complete.length} of ${tests.length} suite${tests.length === 1 ? '' : 's'} reported`,
    ].join(' · '),
  };
}

function summarizeVisual(report: DashboardReport): SummaryVisual {
  const visual = report.visual;
  if (areVisualCountsComparable(report) && visual.comparison.counts) {
    const counts = visual.comparison.counts;
    const notCompared = counts.notCompared ?? 0;
    const total = counts.changed + counts.new + counts.removed + counts.unchanged + notCompared;
    const actionable = counts.changed + counts.new + counts.removed;
    return {
      availability: 'comparable',
      tone: actionable > 0 || notCompared > 0 ? 'warning' : 'success',
      value: `${formatCount(counts.changed)} changed · ${formatCount(counts.new)} new · ${formatCount(counts.removed)} removed`,
      detail: `${formatCount(counts.unchanged)} unchanged · ${formatCount(notCompared)} not compared · ${formatCount(total)} total screenshots.`,
    };
  }
  const status = visual.comparison.status;
  const reason = visual.comparison.reason || visual.reason || visual.baseline.reason;
  if (visual.status === 'not-applicable') {
    return {
      availability: 'not-applicable',
      tone: 'neutral',
      value: 'N/A',
      detail: reason || 'No visual comparison applies to this report.',
    };
  }
  if (status === 'awaiting-baseline') {
    return {
      availability: 'unavailable',
      tone: 'warning',
      value: 'Awaiting baseline',
      detail: reason || 'No valid baseline is available yet; counts are not inferred.',
    };
  }
  if (status === 'failed') {
    return {
      availability: 'unavailable',
      tone: 'failure',
      value: 'Comparison failed',
      detail: reason || 'Screenshot comparison failed; counts are unavailable.',
    };
  }
  if (status === 'not-run') {
    return {
      availability: 'not-applicable',
      tone: 'neutral',
      value: 'Not run',
      detail: reason || 'Screenshot comparison did not run for this report.',
    };
  }
  return {
    availability: 'unavailable',
    tone: status === 'unknown' || status === 'unavailable' ? 'warning' : 'neutral',
    value: statusLabel(status),
    detail: reason || 'No valid comparable baseline/comparison result; counts are not inferred.',
  };
}

function coverageMeter(
  label: string,
  percent: number | null,
  covered: number | null,
  total: number | null,
  unit: string,
): CoverageMeterData {
  const countsKnown = typeof covered === 'number' && typeof total === 'number';
  const detail = countsKnown
    ? `${formatCount(covered)} / ${formatCount(total)} ${unit}`
    : 'Covered/total counts unavailable';
  return {
    label,
    percent: typeof percent === 'number' && Number.isFinite(percent) ? percent : null,
    percentLabel:
      typeof percent === 'number' && Number.isFinite(percent)
        ? formatPercent(percent)
        : 'Unavailable',
    detail,
  };
}

function summarizeCoverageGroup(group: DashboardCoverageGroup): CoverageGroupSummary {
  const totals = group.totals;
  return {
    id: group.id,
    label: group.label,
    statusLabel: statusLabel(group.status),
    reason: group.reason,
    line: totals
      ? coverageMeter(
          'Line coverage',
          totals.linePercent,
          totals.linesCovered,
          totals.linesTotal,
          'lines covered',
        )
      : null,
    branch: totals
      ? coverageMeter(
          'Branch coverage',
          totals.branchPercent,
          totals.branchesCovered,
          totals.branchesTotal,
          'branches covered',
        )
      : null,
  };
}

function coverageSummaryValue(
  status: string,
  groupCount: number,
  groupsWithLine: number,
): string {
  if (groupCount === 0) {
    if (status === 'not-applicable') return 'N/A';
    return statusLabel(status);
  }
  return `${formatCount(groupsWithLine)} of ${formatCount(groupCount)} coverage group${groupCount === 1 ? '' : 's'} with line percentage`;
}

function summarizeCoverage(report: DashboardReport): SummaryCoverage {
  const coverage = report.coverage;
  const groups = coverage.groups.map(summarizeCoverageGroup);
  const groupsWithLine = groups.filter(
    (group) => group.line && group.line.percent !== null,
  ).length;
  const value = coverageSummaryValue(coverage.status, groups.length, groupsWithLine);
  const baseDetail =
    groups.length === 0
      ? 'No coverage groups were published; coverage is not inferred as zero.'
      : 'Line and branch coverage by group; no threshold is inferred and Sonar new-code coverage remains separate.';
  const detail = coverage.reason ? `${coverage.reason} ${baseDetail}` : baseDetail;
  return {
    status: coverage.status,
    statusLabel: statusLabel(coverage.status),
    value,
    detail,
    groups,
  };
}

export function buildDashboardSummary(report: DashboardReport): DashboardSummary {
  return {
    gate: summarizeGate(report),
    reporting: summarizeReporting(report),
    duration: summarizeDuration(report),
    tests: summarizeTests(report.tests),
    visual: summarizeVisual(report),
    coverage: summarizeCoverage(report),
  };
}
