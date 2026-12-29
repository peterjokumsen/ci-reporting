import { describe, expect, it } from 'vitest';
import { summarizeEntries, type ScreenshotManifest } from './manifest';
import {
  captureStatusLabel,
  completenessLabel,
  displayRunValue,
  resolveProjectOverview,
  resolveReportOverview,
  safeRunUrl,
} from './report-provenance';

const entry = {
  platform: 'web' as const,
  app: 'consumer-dashboard',
  device: 'desktop-chrome',
  state: 'populated',
  status: 'unchanged' as const,
  images: { current: 'images/current/consumer-dashboard/desktop-chrome/populated.png' },
};

function manifest(overrides: Partial<ScreenshotManifest> = {}): ScreenshotManifest {
  const entries = overrides.entries ?? [entry];
  return {
    schemaVersion: 1,
    generatedAt: '2026-12-21T12:00:00Z',
    baseline: { label: 'nightly baseline' },
    summary: summarizeEntries(entries),
    entries,
    ...overrides,
  };
}

describe('report provenance overview', () => {
  it('exposes complete current/baseline provenance and compared status', () => {
    const overview = resolveReportOverview(
      manifest({
        current: {
          runId: 123,
          runUrl: 'https://github.com/example-org/example-app/actions/runs/123',
          commit: 'abc1234',
          branch: 'main',
          pullRequest: 42,
          capturedAt: '2026-12-21T11:00:00Z',
          status: 'succeeded',
          scope: 'full',
        },
        baseline: {
          label: 'nightly run #100',
          run: { runId: '100', commit: 'def5678', branch: 'main' },
        },
        capture: { status: 'succeeded', scope: 'full', complete: true },
        comparison: { status: 'compared', complete: true },
      }),
    );

    expect(overview.captureStatusLabel).toBe('Succeeded');
    expect(overview.captureScopeLabel).toBe('Full capture');
    expect(overview.captureCompleteLabel).toBe('Complete');
    expect(overview.comparisonStatusLabel).toBe('Compared');
    expect(overview.comparisonCompleteLabel).toBe('Complete');
    expect(overview.currentRun?.commit).toBe('abc1234');
    expect(overview.baselineRun?.runId).toBe('100');
    expect(overview.notices).toEqual([]);
  });

  it('distinguishes unknown metadata, failed capture, first-run and affected-only scope', () => {
    const legacy = resolveReportOverview(manifest({ baseline: undefined }));
    expect(legacy.captureStatusLabel).toBe('Unknown');
    expect(legacy.captureCompleteLabel).toBe('Unknown');
    expect(legacy.comparisonStatusLabel).toBe('Awaiting baseline');
    expect(legacy.notices.map((notice) => notice.title)).toContain('Awaiting baseline');

    const failed = resolveReportOverview(
      manifest({
        entries: [],
        capture: { status: 'failed', scope: 'affected', complete: false },
        comparison: { status: 'failed', complete: false },
      }),
    );
    expect(failed.captureStatusLabel).toBe('Failed');
    expect(failed.captureScopeLabel).toBe('Affected apps only (PR scope)');
    expect(failed.captureCompleteLabel).toBe('Incomplete');
    expect(failed.comparisonStatusLabel).toBe('Failed');
    expect(failed.notices.map((notice) => notice.title)).toEqual([
      'Incomplete capture',
      'Affected apps only',
      'Comparison failed',
      'Incomplete comparison',
      'Capture failed',
    ]);

    const unavailable = resolveReportOverview(
      manifest({
        baseline: { label: 'none (no baseline found)' },
        capture: { status: 'succeeded', scope: 'full', complete: false },
        comparison: { status: 'unavailable', complete: false },
      }),
    );
    expect(unavailable.comparisonStatusLabel).toBe('Unavailable');
    expect(unavailable.notices.map((notice) => notice.title)).toContain('Comparison unavailable');
    expect(unavailable.notices.map((notice) => notice.title)).toContain('Incomplete capture');
  });

  it('labels partial capture and zero entries distinctly', () => {
    const partial = resolveReportOverview(
      manifest({
        capture: { status: 'partial', complete: false },
        comparison: { status: 'compared' },
      }),
    );
    expect(partial.notices.map((notice) => notice.title)).toContain('Incomplete capture');

    const empty = resolveReportOverview(manifest({ entries: [], capture: { status: 'not-run' } }));
    expect(
      empty.notices.find((notice) => notice.title === 'No screenshot entries')?.body,
    ).toContain('Capture was not run');
    expect(completenessLabel(undefined)).toBe('Unknown');
    expect(completenessLabel(false)).toBe('Incomplete');
  });

  it('resolves per-project retained evidence and current capture separately', () => {
    const project = {
      app: 'consumer-dashboard',
      capture: {
        status: 'not-affected' as const,
        scope: 'affected' as const,
        complete: false,
        reason: 'current-capture-not-affected',
        run: { runId: 102, attempt: 1, commit: 'head123' },
      },
      evidence: {
        retained: true,
        reason: 'current-capture-not-affected',
        run: {
          runId: 101,
          attempt: 2,
          commit: 'old123',
          runUrl: 'https://github.com/org/repo/actions/runs/101',
        },
      },
      baseline: {
        label: 'ci.yml run #90',
        workflow: 'ci.yml',
        artifactName: 'shots',
        artifactId: 123,
        run: { runId: 90, attempt: 1, commit: 'base123' },
      },
    };
    const overview = resolveProjectOverview(project);
    expect(overview.captureStatusLabel).toBe('Not affected');
    expect(overview.captureReason).toBe('current-capture-not-affected');
    expect(overview.evidence?.state).toBe('retained');
    expect(overview.evidence?.label).toBe('Retained evidence');
    expect(overview.evidence?.run?.runId).toBe(101);
    expect(overview.baselineLabel).toBe('ci.yml run #90');
    expect(overview.baselineArtifact).toBe('shots #123');
    expect(captureStatusLabel('not-affected')).toBe('Not affected');

    const resolved = resolveReportOverview(
      manifest({
        capture: { status: 'partial', scope: 'affected', complete: false },
        comparison: { status: 'compared', complete: true },
        projects: [project],
        retention: {
          status: 'applied',
          reason: 'retained-projects',
          retainedProjects: ['consumer-dashboard'],
          retiredProjects: [],
          snapshotRun: { runId: 101, attempt: 2, commit: 'old123' },
        },
      }),
    );
    expect(resolved.projects).toHaveLength(1);
    expect(resolved.retention?.label).toBe('Retained evidence applied');
    expect(resolved.notices.map((notice) => notice.title)).toContain('Retained visual evidence');

    const unavailable = resolveReportOverview(
      manifest({
        retention: {
          status: 'unavailable',
          reason: 'expired-snapshot',
        },
      }),
    );
    expect(unavailable.notices.map((notice) => notice.title)).toContain(
      'Retained visual evidence unavailable',
    );
  });

  it('only exposes safe http(s) links and marks missing identifiers unknown', () => {
    expect(safeRunUrl('https://github.com/org/repo/actions/runs/1')).toBe(
      'https://github.com/org/repo/actions/runs/1',
    );
    expect(safeRunUrl('javascript:alert(1)')).toBeNull();
    expect(safeRunUrl('not a url')).toBeNull();
    expect(displayRunValue(undefined)).toBe('Unknown');
    expect(displayRunValue(123)).toBe('123');
  });
});
