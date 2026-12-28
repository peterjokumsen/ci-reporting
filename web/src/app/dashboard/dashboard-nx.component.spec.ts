import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';
import { DashboardNxComponent } from './dashboard-nx.component';
import {
  GREEN_DASHBOARD_FIXTURE,
  NO_AFFECTED_DASHBOARD_FIXTURE,
  PARTIAL_DASHBOARD_FIXTURE,
  makeDashboardFixture,
} from './fixtures';
import type { DashboardNxSummary } from './dashboard-report';

async function render(report = GREEN_DASHBOARD_FIXTURE) {
  TestBed.resetTestingModule();
  await TestBed.configureTestingModule({ imports: [DashboardNxComponent] }).compileComponents();
  const fixture = TestBed.createComponent(DashboardNxComponent);
  fixture.componentRef.setInput('report', report);
  fixture.detectChanges();
  return fixture;
}

describe('DashboardNxComponent', () => {
  it('renders aggregate, cache, invocations, tasks and available timeline evidence', async () => {
    const fixture = await render();
    const element = fixture.nativeElement as HTMLElement;
    expect(element.textContent).toContain('Nx execution and cache');
    expect(element.textContent).toContain('10.45%');
    expect(element.textContent).toContain('No failed Nx tasks were recorded');
    expect(element.textContent).toContain('Slowest tasks (bounded)');
    expect(element.textContent).toContain('By target');
    expect(element.textContent).toContain('By project');
    expect(element.textContent).toContain('Span 3m 0s');
    expect(element.textContent).toContain('No distributed workers requested');
    expect(element.textContent).toContain('510 estimated credits');
    expect(element.textContent).toContain('Published BYO CI pricing snapshot');
    expect(element.querySelector('[data-invocation="nx-validation"]')).not.toBeNull();
  });

  it('handles unavailable metadata, failures, links and fallback labels', async () => {
    const fixture = await render(
      makeDashboardFixture({
        links: [
          {
            label: 'Nx resource usage report',
            url: 'https://cloud.nx.app/resource',
            kind: 'cloud',
          },
        ],
        nx: {
          reason: 'Partial Nx data',
          cloud: { state: 'enabled', reason: '', runUrl: 'https://cloud.nx.app/run/1' },
          aggregate: {
            tasksAvailable: false,
            cacheHitRatePercent: null,
            cacheableObserved: null,
            tasksTruncated: true,
          },
          invocations: [
            {
              id: 'unavailable',
              available: false,
              metadataComplete: false,
              unavailableReason: null,
              summary: { tasksAvailable: false },
              tasks: [],
            },
            {
              id: 'partial',
              available: true,
              metadataComplete: false,
              unavailableReason: null,
              summary: {
                tasksAvailable: true,
                cacheHitRatePercent: null,
                cacheableObserved: null,
              },
              tasks: [],
            },
          ],
          failedTasks: [{ id: 'failed:task', project: 'p', target: 't', status: 'failed', cache: 'miss', durationSeconds: null }],
          slowestTasks: [],
          byTarget: [],
          byProject: [],
          timeline: { status: 'unavailable', reason: '' },
          criticalPath: { status: 'unavailable', reason: '' },
          resources: null,
          resourceUsage: { status: 'available', mode: 'distributed', reason: '', source: 'nx', sampleCount: 1 },
          workers: { requested: 2, started: 1, stopReason: '' },
          credits: { measured: 5, estimateCredits: null, estimateKind: null, reason: null },
        },
      }),
    );
    const element = fixture.nativeElement as HTMLElement;
    expect(element.textContent).toContain('Partial Nx data');
    expect(element.textContent).toContain('Open Nx Cloud run');
    expect(element.textContent).toContain('Resource usage run');
    expect(element.textContent).toContain('Task and cache measurements are unavailable');
    expect(element.textContent).toContain('Task metadata was truncated');
    expect(element.textContent).toContain('Task metadata unavailable');
    expect(element.textContent).toContain('Task metadata partial');
    expect(element.textContent).toContain('Failed tasks');
    expect(element.textContent).toContain('Slowest tasks unavailable');
    expect(element.textContent).toContain('Target breakdown unavailable');
    expect(element.textContent).toContain('Project breakdown unavailable');
    expect(element.textContent).toContain('Requested 2 · started 1');
    expect(element.textContent).toContain('5 measured credits');
    expect(element.textContent).toContain('no credit estimate available');

    const component = fixture.componentInstance;
    const unavailable: DashboardNxSummary = {
      ...GREEN_DASHBOARD_FIXTURE.nx.aggregate,
      tasksAvailable: false,
    };
    expect(component.hasTaskMetrics()).toBe(false);
    expect(component.cacheRateLabel(unavailable)).toBe('unavailable');
    expect(
      component.cacheRateLabel({
        ...unavailable,
        tasksAvailable: true,
        cacheHitRatePercent: null,
        cacheableObserved: null,
      }),
    ).toContain('no cacheable tasks observed');
    expect(component.taskCount(unavailable, 'total')).toBe('unavailable');
    expect(component.taskCount({ ...unavailable, tasksAvailable: true }, 'missing' as never)).toBe(
      'unavailable',
    );
    expect(component.taskCount({ ...GREEN_DASHBOARD_FIXTURE.nx.aggregate }, 'total')).toBe('69');
  });

  it('renders empty invocations and partial reports', async () => {
    const empty = await render(NO_AFFECTED_DASHBOARD_FIXTURE);
    expect((empty.nativeElement as HTMLElement).textContent).toContain('No invocation records');
    const partial = await render(PARTIAL_DASHBOARD_FIXTURE);
    expect((partial.nativeElement as HTMLElement).textContent).toContain('Incompatible or partial');
    const noWorkers = await render(
      makeDashboardFixture({
        nx: { workers: { requested: 1, started: 0, stopReason: 'cancelled' } },
      }),
    );
    expect((noWorkers.nativeElement as HTMLElement).textContent).toContain('stop reason cancelled');
  });
});
