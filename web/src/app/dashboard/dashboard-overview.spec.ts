import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';
import { DashboardCheckMatrixComponent } from './dashboard-check-matrix.component';
import { GREEN_DASHBOARD_FIXTURE, makeDashboardFixture } from './fixtures';

async function render(report = GREEN_DASHBOARD_FIXTURE) {
  await TestBed.configureTestingModule({ imports: [DashboardCheckMatrixComponent] }).compileComponents();
  const fixture = TestBed.createComponent(DashboardCheckMatrixComponent);
  fixture.componentRef.setInput('report', report);
  fixture.detectChanges();
  return fixture;
}

describe('DashboardCheckMatrixComponent', () => {
  it('resolves job links from consumer-provided report links without hardcoded job hints', async () => {
    const report = makeDashboardFixture({
      gate: {
        results: [
          {
            job: 'deploy-preview',
            result: 'success',
            status: 'success',
            required: true,
            reason: null,
          },
        ],
      },
      links: [
        {
          label: 'deploy-preview',
          url: 'https://github.com/example-org/example-app/actions/runs/1/job/2',
          kind: 'job',
        },
      ],
    });
    const fixture = await render(report);
    const element = fixture.nativeElement as HTMLElement;
    const link = element.querySelector<HTMLAnchorElement>('a[href*="/job/2"]');
    expect(link?.textContent).toContain('Open job');
    expect(fixture.componentInstance.jobUrl('deploy-preview')).toContain('/job/2');
    expect(fixture.componentInstance.jobUrl('unknown-job')).toBeNull();
  });
});

import { DashboardOverviewComponent } from './dashboard-overview.component';
import {
  FAILED_DASHBOARD_FIXTURE,
  NO_AFFECTED_DASHBOARD_FIXTURE,
  PARTIAL_DASHBOARD_FIXTURE,
} from './fixtures';

async function renderOverview(report = GREEN_DASHBOARD_FIXTURE) {
  TestBed.resetTestingModule();
  await TestBed.configureTestingModule({ imports: [DashboardOverviewComponent] }).compileComponents();
  const fixture = TestBed.createComponent(DashboardOverviewComponent);
  fixture.componentRef.setInput('report', report);
  fixture.detectChanges();
  return fixture;
}

describe('DashboardOverviewComponent context and notices', () => {
  it('renders passing, failed and partial reports with diagnostics and links', async () => {
    const green = await renderOverview();
    const greenComponent = green.componentInstance;
    expect(greenComponent.prUrl()).toContain('/pull/343');
    expect(greenComponent.stackContext()).toBe('Targets main');
    expect(greenComponent.elapsedLabel()).toContain('measured through report generation');
    expect(greenComponent.noAffectedLabel()).toBe('Present — affected tasks were recorded');
    expect(greenComponent.scopeSummary()).toContain('validation affected');
    expect((green.nativeElement as HTMLElement).querySelector('a[href*="actions/runs"]')).not.toBeNull();

    const failed = await renderOverview(FAILED_DASHBOARD_FIXTURE);
    const failedText = (failed.nativeElement as HTMLElement).textContent ?? '';
    expect(failedText).toContain('Required gate failed');
    expect(failedText).toContain('Failed or blocked required checks');
    expect(failedText).toContain('gate-failed');
    expect(failedText).toContain('Unified Nx validation');

    const partial = await renderOverview(
      makeDashboardFixture({
        candidate: { pullRequest: null, baseRef: '' },
        run: { elapsedSeconds: null },
        timings: { elapsedSeconds: null, reason: 'not measured' },
        diagnostics: [
          { severity: 'warning', code: 'partial', message: 'Partial evidence', checkId: null, url: null },
          {
            severity: 'error',
            code: 'broken',
            message: 'Broken evidence',
            checkId: 'check',
            url: 'https://github.com/example-org/example-app/actions/runs/1',
          },
        ],
      }),
    );
    const partialElement = partial.nativeElement as HTMLElement;
    expect(partialElement.textContent).toContain('Reporting attention');
    expect(partialElement.textContent).toContain('Partial evidence');
    expect(partialElement.textContent).toContain('Broken evidence');
    expect(partial.componentInstance.prUrl()).toBeNull();
    expect(partial.componentInstance.stackContext()).toBe('Base ref unavailable');
    expect(partial.componentInstance.elapsedLabel()).toContain('not measured');

    const noAffected = await renderOverview(NO_AFFECTED_DASHBOARD_FIXTURE);
    expect(noAffected.componentInstance.noAffectedLabel()).toContain('verified no affected');
    expect((noAffected.nativeElement as HTMLElement).textContent).toContain(
      'None — verified no affected tasks',
    );

    const noElapsed = await renderOverview(
      makeDashboardFixture({
        run: { elapsedSeconds: null },
        timings: { elapsedSeconds: null, reason: '' },
      }),
    );
    expect(noElapsed.componentInstance.elapsedLabel()).toBe('unavailable');
    expect(noElapsed.componentInstance.stackContext()).toBe('Targets main');

    const unknown = await renderOverview(makeDashboardFixture({ noAffected: null }));
    expect(unknown.componentInstance.noAffectedLabel()).toContain('Unknown');
  });

  it('renders matrix empty states and requirement labels', async () => {
    const empty = makeDashboardFixture({
      gate: { results: [] },
      checks: [],
      links: [],
    });
    const fixture = await render(empty);
    const element = fixture.nativeElement as HTMLElement;
    expect(element.textContent).toContain('Required dependency results are unavailable');
    expect(element.textContent).toContain('No individual check rows');
    expect(fixture.componentInstance.jobUrl('')).toBeNull();
    expect(
      fixture.componentInstance.requirementLabel({
        job: 'custom',
        result: 'success',
        status: 'success',
        required: false,
        reason: null,
      }),
    ).toBe('informational');
  });
});

describe('DashboardOverviewComponent metadata readability', () => {
  it('shows short commits with full-SHA disclosure, readable UTC timestamps and grouped links', async () => {
    const fixture = await renderOverview();
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('code.commit-short')?.textContent).toContain('2116b7dfd4fd');
    expect(element.querySelector('details.commit-details code')?.textContent?.trim()).toBe(
      GREEN_DASHBOARD_FIXTURE.candidate.sha,
    );
    expect(element.querySelector('time[datetime="2026-12-25T10:00:00Z"]')?.textContent).toContain(
      'Dec 25, 2026, 10:00 UTC',
    );
    expect(element.querySelector('[data-link-group="workflow"]')?.textContent).toContain(
      'Workflow run',
    );
    expect(element.querySelector('[data-link-group="reports"]')?.textContent).toContain(
      'Screenshot gallery',
    );
    const technical = Array.from(element.querySelectorAll('summary')).find((summary) =>
      summary.textContent?.includes('Technical provenance'),
    );
    expect(technical).toBeDefined();
  });
});
