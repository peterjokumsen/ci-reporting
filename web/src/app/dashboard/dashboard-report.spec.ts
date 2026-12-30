import { describe, expect, it } from 'vitest';
import {
  DASHBOARD_KIND,
  DASHBOARD_SCHEMA_VERSION,
  validateDashboardReport,
} from './dashboard-report';
import {
  FAILED_DASHBOARD_FIXTURE,
  GREEN_DASHBOARD_FIXTURE,
  NO_AFFECTED_DASHBOARD_FIXTURE,
  NO_SCREENSHOT_DASHBOARD_FIXTURE,
  PARTIAL_DASHBOARD_FIXTURE,
  makeDashboardFixture,
} from './fixtures';

describe('dashboard report contract', () => {
  it('validates all synthetic report fixtures', () => {
    for (const fixture of [
      GREEN_DASHBOARD_FIXTURE,
      FAILED_DASHBOARD_FIXTURE,
      NO_SCREENSHOT_DASHBOARD_FIXTURE,
      NO_AFFECTED_DASHBOARD_FIXTURE,
      PARTIAL_DASHBOARD_FIXTURE,
    ]) {
      const result = validateDashboardReport(fixture);
      expect(result.valid, result.errors.join('; ')).toBe(true);
    }
  });

  it('rejects wrong schema/kind, malformed fields and unsafe links', () => {
    const invalidCases: unknown[] = [
      null,
      { ...GREEN_DASHBOARD_FIXTURE, schemaVersion: 2 },
      { ...GREEN_DASHBOARD_FIXTURE, kind: 'other' },
      makeDashboardFixture({
        links: [
          {
            label: 'unsafe',
            url: 'javascript:alert(1)',
            kind: 'run',
          },
        ],
      }),
      makeDashboardFixture({
        checks: [
          {
            id: 'x',
            label: 'x',
            producer: 'validate',
            required: true,
            status: 'not-a-status',
            reason: null,
            durationSeconds: null,
          },
        ],
      }),
      makeDashboardFixture({
        run: { elapsedSeconds: -4 },
      }),
      makeDashboardFixture({
        scope: {
          incremental: {
            affectedProjects: ['ok', 'bad\u0000name'],
          },
        },
      }),
      makeDashboardFixture({
        nx: {
          aggregate: {
            total: -1,
          },
        },
      }),
      makeDashboardFixture({
        tests: [{ ...GREEN_DASHBOARD_FIXTURE.tests[0], projects: 'bad' }],
      }),
      makeDashboardFixture({
        tests: [{ ...GREEN_DASHBOARD_FIXTURE.tests[0], projects: [42] }],
      }),
      makeDashboardFixture({
        tests: [
          {
            ...GREEN_DASHBOARD_FIXTURE.tests[0],
            projects: [{ project: 'consumer-dashboard' }],
          },
        ],
      }),
      makeDashboardFixture({
        tests: [
          {
            ...GREEN_DASHBOARD_FIXTURE.tests[0],
            projects: [
              {
                project: 42,
                status: 'passed',
                total: -1,
                passed: 0,
                failed: 0,
                skipped: 0,
              },
            ],
          },
        ],
      }),
      makeDashboardFixture({
        tests: [
          {
            ...GREEN_DASHBOARD_FIXTURE.tests[0],
            projects: [
              { ...GREEN_DASHBOARD_FIXTURE.tests[0].projects![0], project: 'x'.repeat(200) },
            ],
          },
        ],
      }),
    ];
    for (const value of invalidCases) {
      const result = validateDashboardReport(value);
      expect(result.valid).toBe(false);
      expect(result.report).toBeNull();
      expect(result.errors.length).toBeGreaterThan(0);
    }
  });

  it('does not require consumer-specific e2e fields in scope sides', () => {
    expect(
      Object.keys(GREEN_DASHBOARD_FIXTURE.scope.incremental).some((key) =>
        key.toLowerCase().includes('e2e'),
      ),
    ).toBe(false);

    const withConsumerField = makeDashboardFixture({
      scope: {
        incremental: { consumerE2eStatus: 'synthetic-consumer-status' },
      },
    });
    const result = validateDashboardReport(withConsumerField);
    expect(result.valid, result.errors.join('; ')).toBe(true);
    expect(
      (result.report?.scope.incremental as unknown as Record<string, unknown>)['consumerE2eStatus'],
    ).toBe('synthetic-consumer-status');
  });

  it('validates and preserves per-project visual status and retention diagnostics', () => {
    const withProjects = makeDashboardFixture({
      visual: {
        ...structuredClone(GREEN_DASHBOARD_FIXTURE.visual),
        projects: [
          {
            app: 'consumer-dashboard',
            capture: {
              app: 'consumer-dashboard',
              status: 'not-run',
              scope: 'full',
              complete: false,
              reason: 'current-capture-skipped',
              provenance: null,
            },
            evidence: {
              retained: true,
              reason: 'current-capture-skipped',
              refreshed: 'retained',
              provenance: {
                runId: 90,
                attempt: 2,
                runUrl: 'https://github.com/example-org/example-app/actions/runs/90',
                commit: 'abcdef1234567890abcdef1234567890abcdef12',
                branch: 'main',
                pullRequest: null,
                capturedAt: '2026-12-20T10:00:00Z',
                status: 'succeeded',
                scope: 'full',
              },
            },
            baseline: {
              status: 'valid',
              label: 'ci.yml run #80',
              reason: null,
              provenance: null,
            },
          },
        ],
        retention: {
          status: 'applied',
          reason: 'retained-projects',
          retainedProjects: ['consumer-dashboard'],
          retiredProjects: [],
          expiredProjects: [],
          prunedProjects: [],
          maxProjects: 50,
          maxAgeDays: 30,
          snapshotProvenance: null,
        },
      },
    });
    const valid = validateDashboardReport(withProjects);
    expect(valid.valid, valid.errors.join('; ')).toBe(true);
    expect(valid.report?.visual.projects?.[0].evidence?.retained).toBe(true);
    expect(valid.report?.visual.retention?.status).toBe('applied');

    const invalidCases: unknown[] = [
      makeDashboardFixture({
        visual: { ...structuredClone(GREEN_DASHBOARD_FIXTURE.visual), projects: 'bad' },
      }),
      makeDashboardFixture({
        visual: {
          ...structuredClone(GREEN_DASHBOARD_FIXTURE.visual),
          projects: [
            {
              app: '',
              capture: {
                app: '',
                status: 'succeeded',
                scope: 'full',
                complete: true,
                reason: null,
                provenance: null,
              },
              evidence: null,
              baseline: null,
            },
          ],
        },
      }),
      makeDashboardFixture({
        visual: {
          ...structuredClone(GREEN_DASHBOARD_FIXTURE.visual),
          retention: {
            status: 'applied',
            reason: null,
            retainedProjects: 'not-an-array',
            retiredProjects: [],
            maxProjects: -1,
            maxAgeDays: null,
            snapshotProvenance: null,
          },
        },
      }),
    ];
    for (const invalid of invalidCases) {
      const result = validateDashboardReport(invalid);
      expect(result.valid).toBe(false);
      expect(result.errors.length).toBeGreaterThan(0);
    }
  });

  it('pins the versioned public contract identity', () => {
    expect(GREEN_DASHBOARD_FIXTURE.schemaVersion).toBe(DASHBOARD_SCHEMA_VERSION);
    expect(GREEN_DASHBOARD_FIXTURE.kind).toBe(DASHBOARD_KIND);
    expect(GREEN_DASHBOARD_FIXTURE.nx.aggregate.cacheHitRatePercent).toBe(10.45);
    expect(GREEN_DASHBOARD_FIXTURE.tests.map((item) => item.status)).toContain('not-collected');
  });
});


describe('dashboard report validation coverage', () => {
  function doc(): Record<string, any> {
    return structuredClone(GREEN_DASHBOARD_FIXTURE) as unknown as Record<string, any>;
  }

  function expectInvalid(value: unknown, fragment?: string): void {
    const result = validateDashboardReport(value);
    expect(result.valid).toBe(false);
    expect(result.report).toBeNull();
    expect(result.errors.length).toBeGreaterThan(0);
    if (fragment) {
      expect(result.errors.join(' ')).toContain(fragment);
    }
  }

  it('rejects malformed headers, runs and candidates', () => {
    const missingSchema = doc();
    delete missingSchema['schemaVersion'];
    expectInvalid(missingSchema, 'schemaVersion');
    const badKind = doc();
    badKind['kind'] = 'other';
    expectInvalid(badKind, 'kind');
    const badGenerated = doc();
    badGenerated['generatedAt'] = 'not-a-date';
    expectInvalid(badGenerated, 'generatedAt');
    const badRepository = doc();
    badRepository['repository'] = '';
    expectInvalid(badRepository, 'repository');
    const badNoAffected = doc();
    badNoAffected['noAffected'] = 'yes';
    expectInvalid(badNoAffected, 'noAffected');

    expectInvalid({ ...doc(), run: null }, 'run');
    const missingRunKey = doc();
    delete missingRunKey['run']['title'];
    expectInvalid(missingRunKey, 'run.title');
    const badRun = doc();
    badRun['run']['attempt'] = 0;
    badRun['run']['url'] = 'javascript:alert(1)';
    badRun['run']['elapsedSeconds'] = -1;
    expectInvalid(badRun, 'run.attempt');

    expectInvalid({ ...doc(), candidate: [] }, 'candidate');
    const missingCandidateKey = doc();
    delete missingCandidateKey['candidate']['sha'];
    expectInvalid(missingCandidateKey, 'candidate.sha');
    const badCandidate = doc();
    badCandidate['candidate']['pullRequest'] = -1;
    expectInvalid(badCandidate, 'candidate.pullRequest');
  });

  it('validates visual baseline projects, per-project evidence and retention branches', () => {
    const provenance = {
      runId: 90,
      attempt: 2,
      runUrl: 'https://github.com/example-org/example-app/actions/runs/90',
      commit: 'abcdef1234567890abcdef1234567890abcdef12',
      branch: 'main',
      pullRequest: null,
      capturedAt: '2026-12-20T10:00:00Z',
      status: 'succeeded',
      scope: 'full',
    };
    const baselineProject = {
      app: 'consumer-dashboard',
      status: 'valid',
      label: 'ci.yml run #80',
      reason: null,
      workflow: 'ci.yml',
      artifactName: 'shots',
      artifactId: 80,
      provenance,
    };
    const project = {
      app: 'consumer-dashboard',
      capture: {
        app: 'consumer-dashboard',
        status: 'not-affected',
        scope: 'affected',
        complete: false,
        reason: 'current-capture-not-affected',
        provenance,
      },
      evidence: {
        retained: true,
        reason: 'current-capture-not-affected',
        refreshed: 'retained',
        provenance,
      },
      baseline: {
        status: 'valid',
        label: 'ci.yml run #80',
        reason: null,
        provenance,
      },
    };
    const retention = {
      status: 'applied',
      reason: 'retained-projects',
      retainedProjects: ['consumer-dashboard'],
      retiredProjects: [{ app: 'old-app', retiredAt: '2026-12-29T00:00:00Z', reason: null }],
      expiredProjects: ['expired-app'],
      prunedProjects: ['pruned-app'],
      maxProjects: 50,
      maxAgeDays: 30,
      snapshotProvenance: provenance,
    };
    const makeValid = () => {
      const value = doc();
      value['visual']['baseline']['projects'] = [baselineProject];
      value['visual']['projects'] = [project];
      value['visual']['retention'] = retention;
      return value;
    };
    const valid = validateDashboardReport(makeValid());
    expect(valid.valid, valid.errors.join('; ')).toBe(true);
    expect(valid.report?.visual.projects).toHaveLength(1);
    expect(valid.report?.visual.retention?.status).toBe('applied');

    const mutations: Array<(value: any) => void> = [
      (v) => { v['visual']['baseline'] = null; },
      (v) => { v['visual']['baseline']['projects'] = 'bad'; },
      (v) => { v['visual']['baseline']['projects'] = Array.from({ length: 1001 }, () => baselineProject); },
      (v) => { v['visual']['baseline']['projects'] = [null]; },
      (v) => { v['visual']['baseline']['projects'] = [{ ...baselineProject, app: '' }]; },
      (v) => { v['visual']['baseline']['projects'] = [{ ...baselineProject, status: '' }]; },
      (v) => { v['visual']['baseline']['projects'] = [{ ...baselineProject, reason: 4 }]; },
      (v) => { v['visual']['baseline']['projects'] = [{ ...baselineProject, provenance: { runUrl: 'bad' } }]; },
      (v) => { v['visual']['baseline']['projects'] = [{ ...baselineProject, workflow: 4 }]; },
      (v) => { v['visual']['baseline']['projects'] = [{ ...baselineProject, artifactName: 'x'.repeat(400) }]; },
      (v) => { v['visual']['baseline']['projects'] = [{ ...baselineProject, artifactId: -1 }]; },
      (v) => { v['visual']['baseline']['projects'] = [{ ...baselineProject, artifactId: 'bad' }]; },
      (v) => { v['visual']['projects'] = 'bad'; },
      (v) => { v['visual']['projects'] = Array.from({ length: 1001 }, () => project); },
      (v) => { v['visual']['projects'] = [null]; },
      (v) => { v['visual']['projects'] = [{ ...project, app: '' }]; },
      (v) => { v['visual']['projects'] = [{ ...project, capture: null }]; },
      (v) => { v['visual']['projects'] = [{ ...project, capture: { ...project.capture, app: '' } }]; },
      (v) => { v['visual']['projects'] = [{ ...project, capture: { ...project.capture, status: '' } }]; },
      (v) => { v['visual']['projects'] = [{ ...project, capture: { ...project.capture, complete: 'yes' } }]; },
      (v) => { v['visual']['projects'] = [{ ...project, capture: { ...project.capture, reason: 4 } }]; },
      (v) => { v['visual']['projects'] = [{ ...project, capture: { ...project.capture, provenance: { runUrl: 'bad' } } }]; },
      (v) => { v['visual']['projects'] = [{ ...project, evidence: 'bad' }]; },
      (v) => { v['visual']['projects'] = [{ ...project, evidence: { ...project.evidence, retained: 'yes' } }]; },
      (v) => { v['visual']['projects'] = [{ ...project, evidence: { ...project.evidence, reason: 4 } }]; },
      (v) => { v['visual']['projects'] = [{ ...project, evidence: { ...project.evidence, refreshed: 4 } }]; },
      (v) => { v['visual']['projects'] = [{ ...project, evidence: { ...project.evidence, provenance: { runUrl: 'bad' } } }]; },
      (v) => { v['visual']['projects'] = [{ ...project, baseline: 'bad' }]; },
      (v) => { v['visual']['projects'] = [{ ...project, baseline: { status: '', label: 'x', reason: null, provenance: null } }]; },
      (v) => { v['visual']['retention'] = 'bad'; },
      (v) => { delete v['visual']['retention']['status']; },
      (v) => { v['visual']['retention']['status'] = ''; },
      (v) => { v['visual']['retention']['reason'] = 4; },
      (v) => { v['visual']['retention']['retainedProjects'] = 'bad'; },
      (v) => { v['visual']['retention']['retainedProjects'] = Array.from({ length: 1001 }, () => 'x'); },
      (v) => { v['visual']['retention']['expiredProjects'] = 'bad'; },
      (v) => { v['visual']['retention']['prunedProjects'] = 'bad'; },
      (v) => { v['visual']['retention']['retiredProjects'] = 'bad'; },
      (v) => { v['visual']['retention']['maxProjects'] = -1; },
      (v) => { v['visual']['retention']['maxAgeDays'] = 'bad'; },
      (v) => { v['visual']['retention']['snapshotProvenance'] = { runUrl: 'bad' }; },
      (v) => { v['visual']['baseline']['provenance'] = { ...provenance, attempt: 0 }; },
      (v) => { v['visual']['baseline']['provenance'] = { ...provenance, attempt: -1 }; },
      (v) => { v['visual']['baseline']['provenance'] = { ...provenance, runId: 1, runUrl: 'http://' + 'x'.repeat(2100) }; },
    ];
    for (const [index, mutate] of mutations.entries()) {
      const value = makeValid();
      mutate(value);
      const result = validateDashboardReport(value);
      expect(result.valid, `mutation ${index}: ${result.errors.join('; ')}`).toBe(false);
      expect(result.errors.length).toBeGreaterThan(0);
      expect(result.report).toBeNull();
    }

    const nullable = makeValid();
    nullable['visual']['projects'][0].evidence = null;
    nullable['visual']['projects'][0].baseline = null;
    nullable['visual']['retention'] = null;
    expect(validateDashboardReport(nullable).valid).toBe(true);
  });

  it('rejects malformed scopes, gates and checks', () => {
    expectInvalid({ ...doc(), scope: 'nope' }, 'scope');
    const missingScope = doc();
    delete missingScope['scope']['reason'];
    expectInvalid(missingScope, 'scope.reason');
    const badScopeSide = doc();
    badScopeSide['scope']['incremental']['mode'] = '';
    badScopeSide['scope']['incremental']['targets'] = 'not-array';
    badScopeSide['scope']['incremental']['taskCount'] = -1;
    badScopeSide['scope']['incremental']['affectedProjectsKnown'] = 'yes';
    expectInvalid(badScopeSide, 'scope.incremental');
    const badOverlap = doc();
    badOverlap['scope']['overlap'] = null;
    expectInvalid(badOverlap, 'scope.overlap');

    expectInvalid({ ...doc(), gate: null }, 'gate');
    const missingGate = doc();
    delete missingGate['gate']['results'];
    expectInvalid(missingGate, 'gate.results');
    const badGate = doc();
    badGate['gate']['authoritative'] = 'yes';
    badGate['gate']['failedJobs'] = 'oops';
    badGate['gate']['results'] = [
      null,
      { job: '', result: '', status: '', required: 'yes', reason: 4 },
    ];
    expectInvalid(badGate, 'gate.authoritative');

    expectInvalid({ ...doc(), checks: 'nope' }, 'checks');
    expectInvalid(makeDashboardFixture({ checks: [null] }), 'checks[0]');
    const missingCheck = doc();
    delete missingCheck['checks'][0]['status'];
    expectInvalid(missingCheck, 'checks[0].status');
    const badCheck = doc();
    badCheck['checks'][0]['required'] = 'yes';
    badCheck['checks'][0]['status'] = 'invalid';
    badCheck['checks'][0]['durationSeconds'] = -1;
    expectInvalid(badCheck, 'checks[0].status');
  });

  it('rejects malformed nx, test and coverage data', () => {
    expectInvalid({ ...doc(), nx: null }, 'nx');
    const missingNx = doc();
    delete missingNx['nx']['cloud'];
    expectInvalid(missingNx, 'nx.cloud');
    const badNx = doc();
    badNx['nx']['cloud']['runUrl'] = 'ftp://example.test';
    badNx['nx']['aggregate']['total'] = -1;
    badNx['nx']['aggregate']['tasksAvailable'] = 'yes';
    badNx['nx']['invocations'] = 'no';
    expectInvalid(badNx, 'nx.cloud');

    const badInvocation = doc();
    badInvocation['nx']['invocations'] = [
      {
        id: 'x',
        mode: 'local',
        scope: 'full',
        durationSeconds: -1,
        exitCode: -1,
        available: 'yes',
        metadataComplete: 'yes',
        unavailableReason: 4,
        summary: {},
        tasks: [{ id: 't' }],
      },
    ];
    expectInvalid(badInvocation, 'nx.invocations[0]');

    const badNxLists = doc();
    badNxLists['nx']['slowestTasks'] = [{ id: 1 }];
    badNxLists['nx']['failedTasks'] = [{ id: 1 }];
    badNxLists['nx']['byProject'] = [{ name: 'p', tasks: -1 }];
    badNxLists['nx']['byTarget'] = 'no';
    expectInvalid(badNxLists, 'nx.slowestTasks');

    const badNxSections = doc();
    badNxSections['nx']['timeline'] = { status: 'x', reason: 4, spanSeconds: -1 };
    badNxSections['nx']['criticalPath'] = { status: 'x', reason: 4, durationSeconds: -1 };
    badNxSections['nx']['resourceUsage'] = { status: '', mode: '', reason: 4, source: '', sampleCount: -1 };
    badNxSections['nx']['workers'] = { requested: -1, started: -1, stopReason: 4 };
    badNxSections['nx']['credits'] = { measured: -1, estimateCredits: -1, estimateKind: 4, reason: 4 };
    expectInvalid(badNxSections, 'nx.timeline');

    expectInvalid({ ...doc(), tests: 'no' }, 'tests');
    expectInvalid(makeDashboardFixture({ tests: [null] }), 'tests[0]');
    const badTest = doc();
    badTest['tests'] = [
      {
        id: 't',
        label: 'T',
        platform: 'p',
        producer: 'x',
        status: 'passed',
        total: -1,
        passed: null,
        failed: null,
        skipped: null,
        reason: 4,
        projects: 'bad',
      },
    ];
    expectInvalid(badTest, 'tests[0]');
    expectInvalid(makeDashboardFixture({ tests: [{ ...GREEN_DASHBOARD_FIXTURE.tests[0], projects: [null] }] }), 'tests[0].projects[0]');

    expectInvalid({ ...doc(), coverage: null }, 'coverage');
    const badCoverage = doc();
    badCoverage['coverage']['status'] = '';
    badCoverage['coverage']['groups'] = [
      {
        id: 'c',
        label: 'C',
        status: 'available',
        source: '',
        totals: { linePercent: -1, branchPercent: null, linesCovered: -1, linesTotal: null, branchesCovered: null, branchesTotal: null },
        reports: [null],
        reason: 4,
      },
    ];
    expectInvalid(badCoverage, 'coverage');
    const badCoverageList = doc();
    badCoverageList['coverage']['groups'] = 'no';
    expectInvalid(badCoverageList, 'coverage.groups');
  });

  it('rejects malformed sonar, visual, timings, diagnostics, links and producers', () => {
    expectInvalid({ ...doc(), sonar: null }, 'sonar');
    const badSonar = doc();
    badSonar['sonar']['dashboardUrl'] = 'javascript:alert(1)';
    badSonar['sonar']['status'] = '';
    expectInvalid(badSonar, 'sonar.dashboardUrl');
    const missingSonar = doc();
    delete missingSonar['sonar']['projectKey'];
    expectInvalid(missingSonar, 'sonar.projectKey');

    expectInvalid({ ...doc(), visual: null }, 'visual');
    const badVisual = doc();
    badVisual['visual']['baseline'] = { status: '', label: '', reason: 4, provenance: null };
    badVisual['visual']['capture'] = { status: '', scope: '', complete: 'yes' };
    badVisual['visual']['comparison'] = { status: '', complete: 'yes', comparable: 'yes', reason: 4, counts: null };
    badVisual['visual']['counts'] = { changed: -1, new: null, removed: null, unchanged: null };
    expectInvalid(badVisual, 'visual');
    const badVisualProvenance = doc();
    badVisualProvenance['visual']['baseline']['provenance'] = {
      runId: -1,
      runUrl: 'ftp://x',
      commit: 2,
      branch: 2,
      pullRequest: -1,
      capturedAt: 'bad',
      status: 2,
      scope: 2,
    };
    expectInvalid(badVisualProvenance, 'visual.baseline.provenance');

    expectInvalid({ ...doc(), timings: null }, 'timings');
    const badTimings = doc();
    badTimings['timings']['status'] = '';
    badTimings['timings']['elapsedSeconds'] = -1;
    badTimings['timings']['completedJobSeconds'] = -1;
    badTimings['timings']['jobs'] = [null, { id: -1, name: '', conclusion: 2, durationSeconds: -1, url: 'ftp://x' }];
    expectInvalid(badTimings, 'timings');

    expectInvalid({ ...doc(), diagnostics: 'no' }, 'diagnostics');
    expectInvalid(makeDashboardFixture({ diagnostics: [null] }), 'diagnostics[0]');
    const badDiagnostic = doc();
    badDiagnostic['diagnostics'] = [
      { severity: 'fatal', code: '', message: '', checkId: 2, url: 'ftp://x' },
    ];
    expectInvalid(badDiagnostic, 'diagnostics[0]');

    expectInvalid({ ...doc(), links: 'no' }, 'links');
    expectInvalid(makeDashboardFixture({ links: [null] }), 'links[0]');
    const badLink = doc();
    badLink['links'] = [{ label: '', url: 'javascript:1', kind: 'other' }];
    expectInvalid(badLink, 'links[0]');

    expectInvalid({ ...doc(), producers: 'no' }, 'producers');
    expectInvalid(makeDashboardFixture({ producers: [null] }), 'producers[0]');
    const badProducer = doc();
    badProducer['producers'] = [{ producer: '', label: '', status: '' }];
    expectInvalid(badProducer, 'producers[0]');
  });

  it('exercises synthetic fixture merge helpers', () => {
    const custom = makeDashboardFixture({
      run: { title: 'custom title' },
      extra: { nested: true },
    }) as unknown as Record<string, any>;
    expect(custom['run']['title']).toBe('custom title');
    expect(custom['extra']).toEqual({ nested: true });
    const replaced = makeDashboardFixture({ run: 'not-an-object' } as unknown as Record<string, unknown>) as unknown as Record<string, any>;
    expect(replaced['run']).toBe('not-an-object');
    const nonRecordBase = makeDashboardFixture({ tests: 'replaced' } as unknown as Record<string, unknown>) as unknown as Record<string, any>;
    expect(nonRecordBase['tests']).toBe('replaced');
  });
});
