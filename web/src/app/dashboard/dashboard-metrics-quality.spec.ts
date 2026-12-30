import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';
import { DashboardNxComponent } from './dashboard-nx.component';
import { DashboardQualityComponent } from './dashboard-quality.component';
import type { DashboardReport } from './dashboard-report';
import {
  FAILED_DASHBOARD_FIXTURE,
  GREEN_DASHBOARD_FIXTURE,
  PARTIAL_DASHBOARD_FIXTURE,
  makeDashboardFixture,
} from './fixtures';

async function renderNx(report: DashboardReport) {
  TestBed.resetTestingModule();
  await TestBed.configureTestingModule({ imports: [DashboardNxComponent] }).compileComponents();
  const fixture = TestBed.createComponent(DashboardNxComponent);
  fixture.componentRef.setInput('report', report);
  fixture.detectChanges();
  return fixture;
}

async function renderQuality(report: DashboardReport) {
  TestBed.resetTestingModule();
  await TestBed.configureTestingModule({
    imports: [DashboardQualityComponent],
  }).compileComponents();
  const fixture = TestBed.createComponent(DashboardQualityComponent);
  fixture.componentRef.setInput('report', report);
  fixture.detectChanges();
  return fixture;
}

describe('DashboardNxComponent', () => {
  it('renders exact task/cache/critical-path evidence and metric denominator', async () => {
    const fixture = await renderNx(GREEN_DASHBOARD_FIXTURE);
    const element = fixture.nativeElement as HTMLElement;
    expect(element.textContent).toContain('69 total tasks');
    expect(element.textContent).toContain('7 remote hits');
    expect(element.textContent).toContain('60 misses');
    expect(element.textContent).toContain('10.45% of 67 cacheable observed tasks');
    expect(element.textContent).toContain('consumer-chat:build');
    expect(element.textContent).toContain('15.4s');
    expect(element.textContent).toContain('Span 3m 0s');
    expect(element.textContent).toContain('estimated credits');
    expect(element.textContent).not.toContain('510 measured credits');
  });

  it('shows failed tasks and unavailable rather than fabricated zero metrics', async () => {
    const failed = await renderNx(FAILED_DASHBOARD_FIXTURE);
    const failedElement = failed.nativeElement as HTMLElement;
    expect(failedElement.textContent).toContain('Failed tasks');
    expect(failedElement.textContent).toContain('consumer-dashboard:test:coverage');

    const unavailable = makeDashboardFixture({
      nx: {
        status: 'unavailable',
        aggregate: {
          total: null,
          passed: null,
          failed: null,
          skipped: null,
          cancelled: null,
          unknown: null,
          localCacheHits: null,
          remoteCacheHits: null,
          cacheMisses: null,
          nonCacheable: null,
          unknownCache: null,
          cacheableObserved: null,
          cacheHitRatePercent: null,
          tasksAvailable: false,
          availableInvocations: 0,
          unavailableInvocations: 1,
        },
        invocations: [],
        slowestTasks: [],
        failedTasks: [],
        byProject: [],
        byTarget: [],
      },
    });
    const missing = await renderNx(unavailable);
    const missingElement = missing.nativeElement as HTMLElement;
    expect(missingElement.textContent).toContain('Task and cache measurements are unavailable');
    expect(missingElement.textContent).not.toContain('0 total tasks');
  });

  it('renders partial invocation metadata explicitly', async () => {
    const fixture = await renderNx(PARTIAL_DASHBOARD_FIXTURE);
    expect((fixture.nativeElement as HTMLElement).textContent).toContain(
      'Incompatible or partial data flagged',
    );
  });
});

describe('DashboardQualityComponent', () => {
  it('renders tests, coverage, exact Sonar and comparable visual counts', async () => {
    const fixture = await renderQuality(GREEN_DASHBOARD_FIXTURE);
    const element = fixture.nativeElement as HTMLElement;
    expect(element.textContent).toContain('Browser E2E tests');
    expect(element.textContent).toContain('199');
    expect(element.textContent).toContain('consumer-dashboard');
    expect(element.textContent).toContain('not-collected');
    expect(element.textContent).toContain('Line coverage');
    expect(element.textContent).toContain('45.12%');
    expect(element.textContent).toContain('8,043 / 17,827 lines covered');
    expect(element.textContent).toContain('OK');
    expect(element.textContent).toContain(GREEN_DASHBOARD_FIXTURE.sonar.analysisId);
    expect(element.textContent).toContain('38 changed');
    expect(element.querySelector('a[href*="sonarcloud.io"]')).not.toBeNull();
  });

  it('does not show visual diff counts when the baseline is unavailable', async () => {
    const fixture = await renderQuality(PARTIAL_DASHBOARD_FIXTURE);
    const element = fixture.nativeElement as HTMLElement;
    expect(element.textContent).toContain('unavailable — no valid comparable baseline');
    expect(element.textContent).not.toContain('38 changed');
  });

  it('opens the existing screenshot gallery section on request', async () => {
    const fixture = await renderQuality(GREEN_DASHBOARD_FIXTURE);
    let opened = 0;
    fixture.componentInstance.openScreenshots.subscribe(() => {
      opened += 1;
    });
    const button = Array.from(
      (fixture.nativeElement as HTMLElement).querySelectorAll<HTMLButtonElement>('button'),
    ).find((item) => item.textContent?.includes('Open screenshot gallery section'));
    button!.click();
    expect(opened).toBe(1);
  });

  it('distinguishes current capture status from retained visual evidence and provenance', async () => {
    const fixture = await renderQuality(
      makeDashboardFixture({
        visual: {
          ...structuredClone(GREEN_DASHBOARD_FIXTURE.visual),
          projects: [
            {
              app: 'consumer-dashboard',
              capture: {
                app: 'consumer-dashboard',
                status: 'not-affected',
                scope: 'affected',
                complete: false,
                reason: 'current-capture-not-affected',
                provenance: null,
              },
              evidence: {
                retained: true,
                reason: 'current-capture-not-affected',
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
                provenance: {
                  runId: 80,
                  attempt: 1,
                  runUrl: 'https://github.com/example-org/example-app/actions/runs/80',
                  commit: '1234567890abcdef1234567890abcdef12345678',
                  branch: 'main',
                  pullRequest: null,
                  capturedAt: '2026-12-19T10:00:00Z',
                  status: 'succeeded',
                  scope: 'full',
                },
              },
            },
          ],
          retention: {
            status: 'applied',
            reason: 'retained-projects',
            retainedProjects: ['consumer-dashboard'],
            retiredProjects: [],
            expiredProjects: ['old-app'],
            prunedProjects: ['pruned-app'],
            maxProjects: 50,
            maxAgeDays: 30,
            snapshotProvenance: {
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
        },
      }),
    );
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('[data-testid="visual-retention"]')?.textContent).toContain(
      'Retained visual evidence applied',
    );
    expect(element.querySelector('[data-testid="visual-retention"]')?.textContent).toContain(
      'old-app',
    );
    const row = element.querySelector('[data-testid="visual-projects"] tr[data-project="consumer-dashboard"]');
    expect(row?.textContent).toContain('Not affected');
    expect(row?.textContent).toContain('Retained evidence');
    expect(row?.textContent).toContain('run #90');
    expect(row?.textContent).toContain('attempt 2');
    expect(row?.textContent).toContain('abcdef123456');
    expect(row?.textContent).toContain('ci.yml run #80');
    expect(row?.textContent).toContain('1234567890ab');
  });

  it('labels retention unavailable/none/default and capture statuses truthfully', async () => {
    for (const [status, expected] of [
      ['unavailable', 'Retained visual evidence unavailable'],
      ['none', 'No retained visual evidence'],
      ['other', 'other'],
    ] as const) {
      const fixture = await renderQuality(
        makeDashboardFixture({
          visual: {
            ...structuredClone(GREEN_DASHBOARD_FIXTURE.visual),
            retention: {
              status,
              reason: null,
              retainedProjects: [],
              retiredProjects: [],
              snapshotProvenance: null,
            },
            projects: [
              {
                app: 'alpha',
                capture: {
                  app: 'alpha',
                  status: 'not-run',
                  scope: 'full',
                  complete: false,
                  reason: null,
                  provenance: null,
                },
                evidence: null,
                baseline: null,
              },
            ],
          },
        }),
      );
      const element = fixture.nativeElement as HTMLElement;
      expect(element.querySelector('[data-testid="visual-retention"]')?.textContent).toContain(
        expected,
      );
      expect(element.querySelector('[data-testid="visual-projects"]')?.textContent).toContain(
        'Not run',
      );
    }
    const fixture = await renderQuality(
      makeDashboardFixture({
        visual: {
          ...structuredClone(GREEN_DASHBOARD_FIXTURE.visual),
          projects: [
            {
              app: 'alpha',
              capture: {
                app: 'alpha',
                status: 'custom-status',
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
    );
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('custom-status');
  });

  it('keeps unavailable/missing quality evidence explicit', async () => {
    const fixture = await renderQuality(
      makeDashboardFixture({
        coverage: { status: 'not-applicable', reason: 'No affected coverage reports.', groups: [] },
        tests: [],
        sonar: { status: 'not-applicable', gateStatus: '', reason: 'Main Sonar runs separately.' },
      }),
    );
    const element = fixture.nativeElement as HTMLElement;
    expect(element.textContent).toContain('N/A');
    expect(element.textContent).toContain('No structured test records were published');
    expect(element.textContent).toContain('No coverage groups were published');
    expect(element.textContent).toContain('Main Sonar runs separately');
  });
});

describe('DashboardQualityComponent metadata readability', () => {
  it('renders compact baseline provenance with readable timestamps, short SHA disclosure and grouped links', async () => {
    const fixture = await renderQuality(GREEN_DASHBOARD_FIXTURE);
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('.visual-card code.commit-short')?.textContent).toContain(
      '86217e874ad6',
    );
    expect(element.querySelector('.visual-card details.commit-details code')?.textContent?.trim()).toBe(
      '86217e874ad6932c3656b8d6ba2f372d2d760d5b',
    );
    expect(element.querySelector('time[datetime="2026-12-22T09:44:15Z"]')?.textContent).toContain(
      'Dec 22, 2026, 09:44 UTC',
    );
    expect(element.querySelector('[data-link-group="workflow"]')?.textContent).toContain(
      'SonarCloud dashboard',
    );
  });
});
