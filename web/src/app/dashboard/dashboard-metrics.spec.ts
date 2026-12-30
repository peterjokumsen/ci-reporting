import { describe, expect, it } from 'vitest';
import { buildDashboardSummary } from './dashboard-metrics';
import {
  FAILED_DASHBOARD_FIXTURE,
  GREEN_DASHBOARD_FIXTURE,
  PARTIAL_DASHBOARD_FIXTURE,
  makeDashboardFixture,
} from './fixtures';

describe('buildDashboardSummary', () => {
  it('summarizes gate outcomes, reporting completeness, tests, duration, visual counts and coverage groups', () => {
    const summary = buildDashboardSummary(GREEN_DASHBOARD_FIXTURE);
    expect(summary.gate).toMatchObject({
      status: 'success',
      tone: 'success',
      authoritative: true,
      totalRequired: 4,
      passed: 4,
      failed: 0,
      value: '4 of 4 required passed',
    });
    expect(summary.reporting).toMatchObject({ value: 'complete', tone: 'neutral' });
    expect(summary.reporting.detail).toContain('does not establish CI success');
    expect(summary.duration).toMatchObject({ available: true, value: '8m 16s' });
    expect(summary.tests.value).toBe('205 of 209 tests passed');
    expect(summary.tests.availability).toBe('partial');
    expect(summary.tests.detail).toContain('2 of 3 suites reported');
    expect(summary.tests.tone).toBe('warning');
    expect(summary.visual).toMatchObject({
      availability: 'comparable',
      value: '38 changed · 54 new · 0 removed',
      tone: 'warning',
    });
    expect(summary.visual.detail).toContain('42 unchanged');
    expect(summary.visual.detail).toContain('134 total');
    expect(summary.coverage.statusLabel).toBe('available');
    expect(summary.coverage.groups).toHaveLength(2);
    expect(summary.coverage.groups[0].line?.percent).toBe(45.12);
    expect(summary.coverage.groups[0].line?.detail).toBe('8,043 / 17,827 lines covered');
    expect(summary.coverage.groups[0].branch?.percent).toBe(36.57);
    expect(summary.coverage.detail).toContain('Sonar new-code coverage remains separate');
  });

  it('prioritizes failed gate evidence and reports failed test outcomes', () => {
    const summary = buildDashboardSummary(FAILED_DASHBOARD_FIXTURE);
    expect(summary.gate.tone).toBe('failure');
    expect(summary.gate.failed).toBe(1);
    expect(summary.gate.value).toBe('3 of 4 required passed');
    expect(summary.gate.detail).toContain('1 failed');
    expect(summary.gate.detail).toContain('Failed jobs: validate');

    const failedTests = buildDashboardSummary(
      makeDashboardFixture({
        tests: [
          {
            id: 'unit',
            label: 'Unit tests',
            platform: 'node',
            producer: 'ci',
            status: 'failed',
            total: 4,
            passed: 3,
            failed: 1,
            skipped: 0,
            reason: null,
          },
        ],
      }),
    );
    expect(failedTests.tests.tone).toBe('failure');
    expect(failedTests.tests.value).toBe('3 of 4 tests passed');
    expect(failedTests.tests.detail).toContain('1 failed');
  });

  it('distinguishes cancelled runs and incomplete reporting', () => {
    const cancelled = makeDashboardFixture({
      status: 'cancelled',
      reportingStatus: 'incomplete',
      run: { conclusion: 'cancelled', elapsedSeconds: null },
      gate: {
        status: 'cancelled',
        authoritative: true,
        results: [
          { job: 'validate', result: 'cancelled', status: 'cancelled', required: true, reason: null },
          { job: 'lint', result: 'skipped', status: 'skipped', required: true, reason: null },
          { job: 'docs', result: 'skipped', status: 'skipped', required: false, reason: null },
        ],
      },
      timings: { elapsedSeconds: null, reason: 'timing evidence missing' },
    });
    const summary = buildDashboardSummary(cancelled);
    expect(summary.gate.tone).toBe('failure');
    expect(summary.gate.cancelled).toBe(1);
    expect(summary.gate.skipped).toBe(1);
    expect(summary.gate.totalRequired).toBe(2);
    expect(summary.gate.value).toBe('0 of 2 required passed');
    expect(summary.gate.detail).toContain('1 cancelled');
    expect(summary.reporting).toMatchObject({ value: 'incomplete', tone: 'warning' });
    expect(summary.duration).toMatchObject({ available: false, value: 'Unavailable' });
    expect(summary.duration.detail).toContain('timing evidence missing');
  });

  it('never infers success or zeros from missing gate, test or duration evidence', () => {
    const summary = buildDashboardSummary(
      makeDashboardFixture({
        gate: { status: 'unknown', authoritative: false, results: [] },
        tests: [],
        run: { elapsedSeconds: null },
        timings: { elapsedSeconds: null, reason: null },
      }),
    );
    expect(summary.gate.tone).toBe('warning');
    expect(summary.gate.value).toBe('Unavailable');
    expect(summary.gate.detail).toContain('no zero or success result is inferred');
    expect(summary.tests).toMatchObject({
      availability: 'unavailable',
      value: 'No test records',
      tone: 'neutral',
    });
    expect(summary.duration).toMatchObject({ available: false, value: 'Unavailable' });
    expect(summary.duration.detail).toContain('not treated as zero');
  });

  it('shows N/A and partial states for non-applicable or incomplete visual/coverage/test evidence', () => {
    const summary = buildDashboardSummary(PARTIAL_DASHBOARD_FIXTURE);
    expect(summary.reporting.tone).toBe('warning');
    expect(summary.visual.availability).toBe('unavailable');
    expect(summary.visual.value).toBe('unavailable');
    expect(summary.visual.detail).toContain('Baseline is unavailable');
    expect(summary.visual.value).not.toContain('0 changed');

    const notApplicable = buildDashboardSummary(
      makeDashboardFixture({
        visual: {
          status: 'not-applicable',
          reason: 'No visual comparison configured.',
          baseline: { status: 'not-collected', label: '', reason: null, provenance: null },
          capture: { status: 'not-run', scope: 'full', complete: false },
          comparison: {
            status: 'not-run',
            complete: false,
            comparable: false,
            reason: null,
            counts: null,
          },
          counts: null,
        },
        coverage: { status: 'not-applicable', reason: 'No coverage producer.', groups: [] },
        tests: [
          {
            id: 'unreported',
            label: 'Unreported suite',
            platform: 'node',
            producer: 'ci',
            status: 'not-collected',
            total: null,
            passed: null,
            failed: null,
            skipped: null,
            reason: 'No report',
          },
        ],
      }),
    );
    expect(notApplicable.visual).toMatchObject({ availability: 'not-applicable', value: 'N/A' });
    expect(notApplicable.visual.detail).toContain('No visual comparison configured.');
    expect(notApplicable.coverage).toMatchObject({ statusLabel: 'N/A', value: 'N/A' });
    expect(notApplicable.coverage.groups).toEqual([]);
    expect(notApplicable.coverage.detail).toContain('not inferred as zero');
    expect(notApplicable.tests).toMatchObject({
      availability: 'unavailable',
      value: 'Unavailable',
      tone: 'neutral',
    });
  });

  it('preserves measured zero counts distinctly from unavailable values', () => {
    const zero = buildDashboardSummary(
      makeDashboardFixture({
        tests: [
          {
            id: 'empty',
            label: 'Empty suite',
            platform: 'node',
            producer: 'ci',
            status: 'passed',
            total: 0,
            passed: 0,
            failed: 0,
            skipped: 0,
            reason: null,
          },
        ],
        coverage: {
          status: 'available',
          reason: null,
          groups: [
            {
              id: 'zero',
              label: 'Zero group',
              status: 'available',
              source: 'lcov',
              totals: {
                linePercent: 0,
                branchPercent: 0,
                linesCovered: 0,
                linesTotal: 10,
                branchesCovered: 0,
                branchesTotal: 4,
              },
              reports: [],
              reason: null,
            },
          ],
        },
        visual: {
          comparison: {
            status: 'compared',
            complete: true,
            comparable: true,
            reason: null,
            counts: { changed: 0, new: 0, removed: 0, unchanged: 3 },
          },
          counts: { changed: 0, new: 0, removed: 0, unchanged: 3 },
        },
      }),
    );
    expect(zero.tests).toMatchObject({
      availability: 'available',
      value: '0 of 0 tests passed',
      tone: 'success',
    });
    expect(zero.tests.detail).toContain('0 failed');
    expect(zero.visual).toMatchObject({
      availability: 'comparable',
      value: '0 changed · 0 new · 0 removed',
      tone: 'success',
    });
    expect(zero.visual.detail).toContain('3 unchanged');
    expect(zero.coverage.groups[0].line?.percent).toBe(0);
    expect(zero.coverage.groups[0].line?.percentLabel).toBe('0%');
    expect(zero.coverage.groups[0].branch?.detail).toBe('0 / 4 branches covered');
  });
});

describe('dashboard not-compared counts', () => {
  it('includes not-compared screenshots in visual summary totals and warning tone', () => {
    const report = makeDashboardFixture({
      visual: {
        status: 'compared',
        reason: null,
        baseline: {
          status: 'valid',
          label: 'per-project baselines',
          reason: null,
          provenance: null,
          projects: [],
        },
        capture: { status: 'succeeded', scope: 'affected', complete: true },
        comparison: {
          status: 'compared',
          complete: false,
          comparable: true,
          reason: 'some projects were not compared',
          counts: { changed: 1, new: 0, removed: 0, unchanged: 1, notCompared: 2 },
        },
        counts: { changed: 1, new: 0, removed: 0, unchanged: 1, notCompared: 2 },
      },
    });
    const summary = buildDashboardSummary(report);
    expect(summary.visual.availability).toBe('comparable');
    expect(summary.visual.tone).toBe('warning');
    expect(summary.visual.detail).toContain('2 not compared');
    expect(summary.visual.detail).toContain('4 total screenshots');
  });
});
