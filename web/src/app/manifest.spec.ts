import { describe, expect, it } from 'vitest';
import {
  summarizeEntries,
  validateManifest,
  type ScreenshotManifest,
  type ScreenshotManifestEntry,
} from './manifest';

function makeEntry(overrides: Partial<ScreenshotManifestEntry> = {}): ScreenshotManifestEntry {
  return {
    platform: 'web',
    app: 'consumer-dashboard',
    device: 'desktop-chrome',
    state: 'populated',
    status: 'changed',
    images: {
      current: 'images/current/consumer-dashboard/desktop-chrome/populated.png',
      previous: 'images/previous/consumer-dashboard/desktop-chrome/populated.png',
      diff: 'images/diff/consumer-dashboard/desktop-chrome/populated.png',
    },
    diffPixels: 12,
    comparisonPixels: 400,
    ...overrides,
  };
}

function makeManifest(entries: ScreenshotManifestEntry[]): ScreenshotManifest {
  return {
    schemaVersion: 1,
    generatedAt: '2026-12-21T12:00:00Z',
    baseline: { label: 'nightly' },
    summary: summarizeEntries(entries),
    entries,
  };
}

describe('validateManifest', () => {
  it('accepts web and mobile entries and computes summary', () => {
    const entries = [
      makeEntry(),
      makeEntry({
        platform: 'mobile',
        app: 'mobile-app',
        device: 'iphone-15',
        state: 'ready',
        status: 'unchanged',
        images: { current: 'images/current/mobile-app/iphone-15/ready.png' },
        diffPixels: undefined,
        comparisonPixels: undefined,
      }),
    ];
    const result = validateManifest(makeManifest(entries));

    expect(result.valid).toBe(true);
    expect(result.errors).toEqual([]);
    expect(result.manifest?.entries).toHaveLength(2);
    expect(result.summary).toEqual({
      changed: 1,
      new: 0,
      removed: 0,
      unchanged: 1,
      total: 2,
    });
  });

  it('reports contract violations', () => {
    const tests: Array<{ name: string; value: unknown; error: string }> = [
      { name: 'non-object', value: null, error: 'manifest must be a JSON object' },
      {
        name: 'schema version',
        value: { ...makeManifest([makeEntry()]), schemaVersion: 2 },
        error: 'schemaVersion must be 1',
      },
      {
        name: 'generatedAt',
        value: { ...makeManifest([makeEntry()]), generatedAt: 'not-a-date' },
        error: 'generatedAt must be an ISO timestamp',
      },
      {
        name: 'platform',
        value: makeManifest([makeEntry({ platform: 'desktop' as never })]),
        error: 'platform must be web or mobile',
      },
      {
        name: 'status',
        value: {
          ...makeManifest([makeEntry()]),
          entries: [{ ...makeEntry(), status: 'unknown' }],
        },
        error: 'status must be changed, new, removed, unchanged, or not-compared',
      },
      {
        name: 'unsafe path',
        value: makeManifest([
          makeEntry({ images: { ...makeEntry().images, current: '../secret.png' } }),
        ]),
        error: 'must be a relative path inside the report',
      },
      {
        name: 'missing diff',
        value: makeManifest([makeEntry({ images: { ...makeEntry().images, diff: undefined } })]),
        error: 'images.diff is required for changed entries',
      },
      {
        name: 'new missing current',
        value: makeManifest([
          makeEntry({
            status: 'new',
            images: {},
            diffPixels: undefined,
            comparisonPixels: undefined,
          }),
        ]),
        error: 'images.current is required for new entries',
      },
      {
        name: 'removed missing previous',
        value: makeManifest([
          makeEntry({
            status: 'removed',
            images: {},
            diffPixels: undefined,
            comparisonPixels: undefined,
          }),
        ]),
        error: 'images.previous is required for removed entries',
      },
      {
        name: 'summary mismatch',
        value: {
          ...makeManifest([makeEntry()]),
          summary: { changed: 2, new: 0, removed: 0, unchanged: 0, total: 2 },
        },
        error: 'summary counts do not match entries',
      },
      {
        name: 'duplicate entries',
        value: makeManifest([makeEntry(), makeEntry()]),
        error: 'duplicates',
      },
      {
        name: 'changed pixels',
        value: makeManifest([makeEntry({ diffPixels: 0 })]),
        error: 'diffPixels must be greater than 0',
      },
      {
        name: 'missing baseline label',
        value: { ...makeManifest([makeEntry()]), baseline: {} },
        error: 'baseline.label must be a non-empty string',
      },
    ];

    for (const test of tests) {
      const result = validateManifest(test.value);
      expect(result.valid, test.name).toBe(false);
      expect(result.manifest, test.name).toBeNull();
      expect(result.errors.join(' '), test.name).toContain(test.error);
    }
  });

  it('rejects encoded directory traversal in every image asset path', () => {
    const encodedTraversalPaths = [
      'images/current/%2e%2e/secret.png',
      'images/current/%2E%2E/%2E%2E/secret.png',
      'images/current/..%2fsecret.png',
      'images/current/%2e%2e%2fsecret.png',
      'images/current/..%5csecret.png',
      'images/current/%2fsecret.png',
      'images/current/%252e%252e%252fsecret.png',
      'images/current/%zz.png',
    ];
    for (const field of ['current', 'previous', 'diff'] as const) {
      for (const path of encodedTraversalPaths) {
        const value = makeManifest([
          makeEntry({
            images: {
              ...makeEntry().images,
              [field]: path,
            },
          }),
        ]);
        const result = validateManifest(value);
        expect(result.valid, `${field} ${path}`).toBe(false);
        expect(result.errors.join(' '), `${field} ${path}`).toContain(
          'must be a relative path inside the report',
        );
      }
    }
  });

  it('accepts optional provenance metadata and rejects invalid metadata', () => {
    const withMetadata = {
      ...makeManifest([makeEntry()]),
      baseline: {
        label: 'nightly run #10',
        run: {
          runId: 10,
          runUrl: 'https://github.com/org/repo/actions/runs/10',
          commit: 'abc1234',
          branch: 'main',
          pullRequest: 12,
          capturedAt: '2026-12-21T03:00:00Z',
          status: 'succeeded',
          scope: 'full',
        },
      },
      current: {
        runId: '11',
        runUrl: 'https://github.com/org/repo/actions/runs/11',
        commit: 'def5678',
        branch: 'feat/x',
        status: 'succeeded',
        scope: 'affected',
      },
      capture: { status: 'partial', scope: 'affected', complete: false, apps: ['consumer-dashboard'] },
      comparison: { status: 'compared', complete: true },
    };
    const valid = validateManifest(withMetadata);
    expect(valid.valid).toBe(true);
    expect(valid.manifest?.current?.pullRequest).toBeUndefined();
    expect(valid.manifest?.baseline?.run?.runId).toBe(10);
    expect(valid.manifest?.capture?.scope).toBe('affected');
    expect(valid.manifest?.comparison?.status).toBe('compared');

    const invalidCases: unknown[] = [
      { ...withMetadata, current: { runUrl: 'javascript:alert(1)' } },
      { ...withMetadata, current: { runId: -1 } },
      { ...withMetadata, current: { pullRequest: 0 } },
      { ...withMetadata, baseline: { label: 'nightly', run: { capturedAt: 'yesterday' } } },
      { ...withMetadata, capture: { status: 'unknown-status' } },
      { ...withMetadata, capture: { complete: 'yes' } },
      { ...withMetadata, comparison: { status: 'maybe' } },
    ];
    for (const value of invalidCases) {
      const result = validateManifest(value);
      expect(result.valid).toBe(false);
      expect(result.errors.length).toBeGreaterThan(0);
    }
  });

  it('validates first-run, partial/failed captures and unavailable baseline provenance fixtures', () => {
    const shared = {
      ...makeManifest([makeEntry()]),
      current: {
        runId: 101,
        runUrl: 'https://github.com/org/repo/actions/runs/101',
        commit: 'head456',
        branch: 'feat/x',
        pullRequest: 42,
        capturedAt: '2026-12-22T03:00:00Z',
        status: 'succeeded',
        scope: 'affected',
      },
      capture: { status: 'partial', scope: 'affected', complete: false, apps: ['consumer-dashboard'] },
      comparison: { status: 'compared', complete: true },
    };
    const valid = validateManifest({
      ...shared,
      baseline: {
        label: 'nightly-e2e.yml run #100',
        run: {
          runId: 100,
          runUrl: 'https://github.com/org/repo/actions/runs/100',
          commit: 'base123',
          branch: 'main',
          capturedAt: '2026-12-21T03:00:00Z',
          status: 'succeeded',
          scope: 'full',
        },
      },
    });
    expect(valid.valid).toBe(true);
    expect(valid.manifest?.current?.pullRequest).toBe(42);
    expect(valid.manifest?.baseline?.run?.commit).toBe('base123');

    const firstRun = validateManifest({
      ...makeManifest([]),
      baseline: { label: 'none (first run - no baseline yet)' },
      current: shared.current,
      capture: { status: 'succeeded', scope: 'full', complete: true },
      comparison: { status: 'awaiting-baseline', complete: false },
    });
    expect(firstRun.valid).toBe(true);

    const failed = validateManifest({
      ...makeManifest([]),
      baseline: { label: 'unavailable (baseline artifact missing or expired)' },
      current: { ...shared.current, status: 'failed' },
      capture: { status: 'failed', scope: 'full', complete: false },
      comparison: { status: 'unavailable', complete: false },
    });
    expect(failed.valid).toBe(true);
    expect(failed.summary.total).toBe(0);
  });

  it('preserves baseline reason and run attempt metadata', () => {
    const result = validateManifest({
      ...makeManifest([]),
      baseline: {
        label: 'unavailable (baseline artifact incompatible)',
        reason: 'artifact-incompatible',
        run: { runId: 100, attempt: 2 },
      },
      current: { runId: 101, attempt: 1 },
    });
    expect(result.valid).toBe(true);
    expect(result.manifest?.baseline?.reason).toBe('artifact-incompatible');
    expect(result.manifest?.baseline?.run?.attempt).toBe(2);
    expect(result.manifest?.current?.attempt).toBe(1);
  });

  it('validates per-project capture, retained evidence, baseline and retention contracts', () => {
    const base = makeManifest([makeEntry()]);
    const value = {
      ...base,
      capture: { status: 'partial', scope: 'affected', complete: false },
      baseline: {
        label: 'per-project baselines',
        reason: 'mixed-baselines',
        projects: [
          {
            app: 'consumer-dashboard',
            status: 'available',
            label: 'ci.yml run #90',
            workflow: 'ci.yml',
            artifactName: 'shots',
            artifactId: 123,
            run: { runId: 90, attempt: 2, commit: 'base123', branch: 'main' },
          },
          {
            app: 'other-app',
            status: 'awaiting-baseline',
            label: 'none (no compatible baseline for other-app)',
            reason: 'no-prior-baseline',
          },
        ],
      },
      projects: [
        {
          app: 'consumer-dashboard',
          capture: {
            status: 'not-affected',
            scope: 'affected',
            complete: false,
            reason: 'current-capture-not-affected',
            run: { runId: 100, attempt: 1, commit: 'head123', branch: 'main' },
          },
          evidence: {
            retained: true,
            reason: 'current-capture-not-affected',
            run: { runId: 80, attempt: 2, commit: 'old123', branch: 'main' },
          },
          baseline: {
            label: 'ci.yml run #90',
            workflow: 'ci.yml',
            artifactName: 'shots',
            artifactId: 123,
            run: { runId: 90, attempt: 2, commit: 'base123', branch: 'main' },
          },
        },
      ],
      retention: {
        status: 'applied',
        reason: 'retained-projects',
        retainedProjects: ['consumer-dashboard'],
        retiredProjects: [
          { app: 'retired-app', retiredAt: '2026-12-29T00:00:00Z', reason: 'explicit-retirement' },
        ],
        expiredProjects: ['expired-app'],
        prunedProjects: ['pruned-app'],
        maxProjects: 50,
        maxAgeDays: 30,
        snapshotRun: { runId: 80, attempt: 2, commit: 'old123', branch: 'main' },
      },
    };
    const result = validateManifest(value);
    expect(result.valid, result.errors.join('; ')).toBe(true);
    expect(result.manifest?.projects?.[0].evidence?.retained).toBe(true);
    expect(result.manifest?.retention?.retiredProjects).toHaveLength(1);
    expect(result.manifest?.baseline?.projects?.[0].artifactId).toBe(123);

    const invalidCases: unknown[] = [
      { ...value, projects: [{ ...value.projects[0], app: '' }] },
      {
        ...value,
        projects: [{ ...value.projects[0], capture: { status: 'wat' } }],
      },
      {
        ...value,
        projects: [
          {
            ...value.projects[0],
            evidence: { retained: true },
          },
        ],
      },
      {
        ...value,
        projects: [value.projects[0], value.projects[0]],
      },
      {
        ...value,
        retention: { ...value.retention, status: 'restored' },
      },
      {
        ...value,
        retention: {
          ...value.retention,
          retiredProjects: [{ app: 'old', retiredAt: 'yesterday' }],
        },
      },
      {
        ...value,
        baseline: {
          ...value.baseline,
          projects: [{ ...value.baseline.projects[0], status: 'unknown-status' }],
        },
      },
      {
        ...value,
        baseline: {
          ...value.baseline,
          projects: [value.baseline.projects[0], value.baseline.projects[0]],
        },
      },
      {
        ...value,
        projects: [
          {
            ...value.projects[0],
            baseline: { label: '' },
          },
        ],
      },
    ];
    for (const invalid of invalidCases) {
      const invalidResult = validateManifest(invalid);
      expect(invalidResult.valid).toBe(false);
      expect(invalidResult.errors.length).toBeGreaterThan(0);
    }
  });

  it('covers per-project, baseline and retention validation branches', () => {
    const entry = makeEntry();
    const baselineProject = {
      app: 'consumer-dashboard',
      status: 'available',
      label: 'ci.yml run #90',
      reason: 'available',
      workflow: 'ci.yml',
      artifactName: 'shots',
      artifactId: 12,
      run: { runId: 90, attempt: 1, commit: 'abc', branch: 'main' },
    };
    const project = {
      app: 'consumer-dashboard',
      capture: {
        status: 'not-affected',
        scope: 'affected',
        complete: false,
        reason: 'project-not-affected',
        run: { runId: 100, attempt: 2, commit: 'def', branch: 'main' },
      },
      evidence: {
        run: { runId: 90, attempt: 1, commit: 'abc', branch: 'main' },
        retained: true,
        reason: 'current-capture-not-affected',
        refreshed: 'retained',
      },
      baseline: baselineProject,
    };
    const retention = {
      status: 'applied',
      reason: 'retained-projects',
      retainedProjects: ['consumer-dashboard'],
      retiredProjects: [
        { app: 'old-app', retiredAt: '2026-12-29T00:00:00Z', reason: 'explicit-retirement' },
      ],
      expiredProjects: ['expired-app'],
      prunedProjects: ['pruned-app'],
      maxProjects: 50,
      maxAgeDays: 30,
      snapshotRun: { runId: 90, attempt: 1, commit: 'abc', branch: 'main' },
    };
    const validValue = {
      ...makeManifest([entry]),
      baseline: { label: 'per-project baselines', projects: [baselineProject] },
      capture: { status: 'not-affected', scope: 'affected', complete: false, apps: ['consumer-dashboard'], run: { runId: 100 } },
      comparison: { status: 'compared', complete: true, run: { runId: 100 } },
      projects: [project],
      retention,
    };
    const valid = validateManifest(validValue);
    expect(valid.valid, valid.errors.join('; ')).toBe(true);
    expect(valid.manifest?.projects?.[0].baseline?.artifactId).toBe(12);
    expect(valid.manifest?.retention?.snapshotRun?.runId).toBe(90);

    // Exercise path/report edge cases.
    for (const path of ['back\\slash.png', 'drive:path.png', '/absolute.png', '%2e%2e/secret.png']) {
      const result = validateManifest({
        ...makeManifest([]),
        entries: [{ ...entry, status: 'unchanged', images: { current: path } }],
        summary: { changed: 0, new: 0, removed: 0, unchanged: 1, total: 1 },
      });
      expect(result.valid).toBe(false);
    }
    expect(validateManifest({ ...makeManifest([]), entries: 'bad' }).valid).toBe(false);
    expect(validateManifest({ ...makeManifest([]), entries: [null] }).valid).toBe(false);
    expect(validateManifest({ ...makeManifest([]), entries: [{ ...entry, images: {} }] }).valid).toBe(false);
    expect(validateManifest({ ...makeManifest([]), entries: [{ ...entry, app: '', diffPixels: 'x' }] }).valid).toBe(false);
    expect(validateManifest({ ...makeManifest([]), summary: null }).valid).toBe(false);
    expect(validateManifest({ ...makeManifest([]), summary: { changed: 'x', new: 0, removed: 0, unchanged: 0, total: 0 } }).valid).toBe(false);
    expect(validateManifest({ ...validValue, current: null }).valid).toBe(false);
    expect(validateManifest({ ...validValue, capture: null }).valid).toBe(false);
    expect(validateManifest({ ...validValue, comparison: null }).valid).toBe(false);
    expect(validateManifest({ ...validValue, expected: 'bad' }).valid).toBe(false);
    expect(validateManifest({ ...validValue, expected: [null] }).valid).toBe(false);

    const invalidMutations: Array<(value: any) => void> = [
      (v) => { v.baseline.projects = 'bad'; },
      (v) => { v.baseline.projects = Array.from({ length: 1001 }, () => baselineProject); },
      (v) => { v.baseline.projects = [null]; },
      (v) => { v.baseline.projects = [{ ...baselineProject, app: '' }]; },
      (v) => { v.baseline.projects = [v.baseline.projects[0], { ...v.baseline.projects[0] }]; },
      (v) => { v.baseline.projects = [{ ...baselineProject, status: 'bad' }]; },
      (v) => { v.baseline.projects = [{ ...baselineProject, label: '' }]; },
      (v) => { v.baseline.projects = [{ ...baselineProject, reason: 4 }]; },
      (v) => { v.baseline.projects = [{ ...baselineProject, workflow: '' }]; },
      (v) => { v.baseline.projects = [{ ...baselineProject, artifactId: -1 }]; },
      (v) => { v.baseline.projects = [{ ...baselineProject, run: { runId: -1 } }]; },
      (v) => { v.retention.retainedProjects = 'bad'; },
      (v) => { v.retention.retainedProjects = [42]; },
      (v) => { v.retention.expiredProjects = 'bad'; },
      (v) => { v.retention.prunedProjects = 'bad'; },
      (v) => { v.retention.maxProjects = 0; },
      (v) => { v.retention.maxAgeDays = -1; },
      (v) => { v.retention.retiredProjects = 'bad'; },
      (v) => { v.retention.retiredProjects = [null]; },
      (v) => { v.retention.retiredProjects = [{ ...retention.retiredProjects[0], app: '' }]; },
      (v) => { v.retention.retiredProjects = [{ ...retention.retiredProjects[0], retiredAt: 'bad' }]; },
      (v) => { v.retention.retiredProjects = [{ ...retention.retiredProjects[0], reason: '' }]; },
      (v) => { v.retention.snapshotRun = { runUrl: 'ftp://bad' }; },
      (v) => { v.projects = 'bad'; },
      (v) => { v.projects = [null]; },
      (v) => { v.projects = [{ ...project, app: '' }]; },
      (v) => { v.projects = [project, project]; },
      (v) => { v.projects = [{ ...project, capture: 'bad' }]; },
      (v) => { v.projects = [{ ...project, capture: { ...project.capture, status: 'bad' } }]; },
      (v) => { v.projects = [{ ...project, capture: { ...project.capture, scope: 'bad' } }]; },
      (v) => { v.projects = [{ ...project, capture: { ...project.capture, complete: 'yes' } }]; },
      (v) => { v.projects = [{ ...project, capture: { ...project.capture, reason: '' } }]; },
      (v) => { v.projects = [{ ...project, capture: { ...project.capture, run: { runUrl: 'ftp://bad' } } }]; },
      (v) => { v.projects = [{ ...project, evidence: 'bad' }]; },
      (v) => { v.projects = [{ ...project, evidence: { ...project.evidence, retained: 'yes' } }]; },
      (v) => { v.projects = [{ ...project, evidence: { ...project.evidence, reason: '' } }]; },
      (v) => { v.projects = [{ ...project, evidence: { ...project.evidence, refreshed: '' } }]; },
      (v) => { v.projects = [{ ...project, evidence: { retained: true } }]; },
      (v) => { v.projects = [{ ...project, evidence: { ...project.evidence, run: { runId: -1 } } }]; },
      (v) => { v.projects = [{ ...project, baseline: { label: '' } }]; },
      (v) => { v.retention.status = 'bad'; },
    ];
    for (const [index, mutate] of invalidMutations.entries()) {
      const value = structuredClone(validValue);
      mutate(value);
      const result = validateManifest(value);
      expect(result.valid, `mutation ${index}: ${result.errors.join('; ')}`).toBe(false);
    }
        // Explicitly test retention non-object separately.
    const retentionObject = structuredClone(validValue) as any;
    retentionObject.retention = [];
    expect(validateManifest(retentionObject).valid).toBe(false);
  });

  it('validates optional expected coverage metadata separately from entries and summary', () => {
    const scenarios = [
      {
        platform: 'web' as const,
        app: 'consumer-shell',
        device: 'pixel-7',
        state: 'mobile-overflow-open',
        theme: 'dark' as const,
      },
      {
        platform: 'web' as const,
        app: 'consumer-shell',
        device: 'desktop-chrome',
        state: 'mobile-overflow-open',
        theme: 'dark' as const,
        outcome: 'not-applicable' as const,
      },
    ];
    const valid = validateManifest({
      ...makeManifest([makeEntry()]),
      expected: scenarios,
    });
    expect(valid.valid).toBe(true);
    expect(valid.manifest?.expected).toEqual(scenarios);
    expect(valid.summary.total).toBe(1);
    expect(valid.manifest?.entries).toHaveLength(1);

    for (const invalid of [
      [{ ...scenarios[0], platform: 'desktop' }],
      [{ ...scenarios[0], state: '' }],
      [{ ...scenarios[0], theme: 'sepia' }],
      [{ ...scenarios[0], outcome: 'ignored' }],
      [scenarios[0], scenarios[0]],
    ]) {
      const result = validateManifest({
        ...makeManifest([makeEntry()]),
        expected: invalid,
      });
      expect(result.valid).toBe(false);
      expect(result.errors.length).toBeGreaterThan(0);
    }
  });
});

describe('validateManifest not-compared contract', () => {
  const notCompared: ScreenshotManifestEntry = {
    platform: 'web',
    app: 'beta-app',
    device: 'desktop',
    state: 'ready',
    status: 'not-compared',
    comparisonStatus: 'awaiting-baseline',
    comparisonReason: 'no-prior-baseline',
    images: { current: 'images/current/beta-app/desktop/ready.png' },
  };

  it('accepts explicit not-compared entries and summary counts', () => {
    const manifest = makeManifest([makeEntry(), notCompared]);
    const result = validateManifest(manifest);
    expect(result.valid, result.errors.join('; ')).toBe(true);
    expect(result.summary).toMatchObject({ unchanged: 0, notCompared: 1, total: 2 });
    expect(result.manifest?.entries[1]).toMatchObject({
      status: 'not-compared',
      comparisonStatus: 'awaiting-baseline',
      comparisonReason: 'no-prior-baseline',
    });
  });

  it('rejects malformed not-compared states and fictitious comparison assets', () => {
    const valid = {
      ...makeManifest([notCompared]),
    };
    const invalid: unknown[] = [
      { ...makeManifest([]), entries: [{ ...notCompared, comparisonStatus: undefined }], summary: summarizeEntries([{ ...notCompared, comparisonStatus: undefined }]) },
      { ...makeManifest([]), entries: [{ ...notCompared, comparisonStatus: 'compared' as never }], summary: summarizeEntries([{ ...notCompared, comparisonStatus: 'compared' as never }]) },
      { ...makeManifest([]), entries: [{ ...notCompared, comparisonReason: '' }], summary: summarizeEntries([{ ...notCompared, comparisonReason: '' }]) },
      { ...makeManifest([]), entries: [{ ...notCompared, images: { current: 'images/current/beta-app/desktop/ready.png', previous: 'images/previous/x.png', diff: 'images/diff/x.png' } }], summary: summarizeEntries([notCompared]) },
      { ...makeManifest([]), entries: [{ ...notCompared, diffPixels: 1, comparisonPixels: 100 }], summary: summarizeEntries([notCompared]) },
      { ...valid, summary: { changed: 0, new: 0, removed: 0, unchanged: 0, notCompared: 0, total: 1 } },
      { ...makeManifest([{ ...makeEntry(), comparisonStatus: 'awaiting-baseline', comparisonReason: 'x' }]) },
    ];
    for (const value of invalid) {
      const result = validateManifest(value);
      expect(result.valid).toBe(false);
      expect(result.errors.length).toBeGreaterThan(0);
    }
  });
});
