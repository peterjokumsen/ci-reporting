import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';
import { DashboardSummaryComponent } from './dashboard-summary.component';
import { FAILED_DASHBOARD_FIXTURE, GREEN_DASHBOARD_FIXTURE, makeDashboardFixture } from './fixtures';

async function render(report = GREEN_DASHBOARD_FIXTURE, screenshotsAvailable = true) {
  TestBed.resetTestingModule();
  await TestBed.configureTestingModule({ imports: [DashboardSummaryComponent] }).compileComponents();
  const fixture = TestBed.createComponent(DashboardSummaryComponent);
  fixture.componentRef.setInput('report', report);
  fixture.componentRef.setInput('screenshotsAvailable', screenshotsAvailable);
  fixture.detectChanges();
  return fixture;
}

describe('DashboardSummaryComponent', () => {
  it('renders accessible summary cards, coverage meters and evidence paths', async () => {
    const fixture = await render();
    const element = fixture.nativeElement as HTMLElement;
    const text = element.textContent ?? '';
    expect(element.querySelector('#dashboard-summary-title')?.textContent).toContain(
      'CI results summary',
    );
    expect(element.querySelector('[data-testid="summary-gate"]')?.textContent).toContain(
      '4 of 4 required passed',
    );
    expect(element.querySelector('[data-testid="summary-reporting"]')?.textContent).toContain(
      'does not establish CI success',
    );
    expect(text).toContain('38 changed · 54 new · 0 removed');
    expect(text).toContain('8m 16s');
    expect(element.querySelectorAll('ci-dashboard-coverage-meter')).toHaveLength(4);
    const progress = element.querySelector<HTMLElement>('[role="progressbar"]');
    expect(progress?.getAttribute('aria-valuenow')).toBe('45.12');
    expect(progress?.getAttribute('aria-valuetext')).toContain('45.12%');

    let quality = 0;
    let screenshots = 0;
    fixture.componentInstance.openQuality.subscribe(() => (quality += 1));
    fixture.componentInstance.openScreenshots.subscribe(() => (screenshots += 1));
    const buttons = Array.from(element.querySelectorAll('button'));
    buttons.find((button) => button.textContent?.includes('Tests & quality'))!.click();
    buttons.find((button) => button.textContent?.includes('Screenshot changes'))!.click();
    expect(quality).toBe(1);
    expect(screenshots).toBe(1);
    expect(element.querySelector('a[href="#dashboard-check-matrix-title"]')).not.toBeNull();
  });

  it('highlights failures and omits screenshot path when screenshots are unavailable', async () => {
    const fixture = await render(FAILED_DASHBOARD_FIXTURE, false);
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('[data-testid="summary-gate"]')?.getAttribute('data-tone')).toBe(
      'failure',
    );
    expect(element.textContent).toContain('3 of 4 required passed');
    expect(
      Array.from(element.querySelectorAll('button')).some((button) =>
        button.textContent?.includes('Screenshot changes'),
      ),
    ).toBe(false);
  });

  it('renders unavailable coverage percentages without a fake zero progressbar', async () => {
    const fixture = await render(
      makeDashboardFixture({
        coverage: {
          status: 'available',
          groups: [
            {
              id: 'partial',
              label: 'Partial group',
              status: 'partial',
              source: 'lcov',
              totals: {
                linePercent: null,
                branchPercent: 50,
                linesCovered: null,
                linesTotal: null,
                branchesCovered: 1,
                branchesTotal: 2,
              },
              reports: [],
              reason: 'line data missing',
            },
          ],
        },
      }),
    );
    const element = fixture.nativeElement as HTMLElement;
    expect(element.textContent).toContain('Unavailable');
    expect(element.querySelectorAll('[role="progressbar"]')).toHaveLength(1);
    expect(element.querySelector('[role="progressbar"]')?.getAttribute('aria-valuenow')).toBe('50');
    expect(element.textContent).toContain('Covered/total counts unavailable');
  });
});
