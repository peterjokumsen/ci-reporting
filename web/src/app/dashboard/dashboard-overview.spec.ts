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
