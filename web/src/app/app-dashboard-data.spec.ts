import { TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AppComponent } from './app.component';
import { DashboardDataService } from './dashboard/dashboard-data.service';
import { GREEN_DASHBOARD_FIXTURE } from './dashboard/fixtures';
import { summarizeEntries, type ScreenshotManifest } from './manifest';
import { ReportDataService } from './report-data.service';

const manifest: ScreenshotManifest = {
  schemaVersion: 1,
  generatedAt: '2026-12-25T10:00:00Z',
  baseline: { label: 'nightly baseline' },
  summary: summarizeEntries([]),
  entries: [],
};

afterEach(() => {
  window.history.replaceState(null, '', '/');
  TestBed.resetTestingModule();
  vi.restoreAllMocks();
});

describe('AppComponent dashboard data loading', () => {
  it('loads the structured dashboard report and marks dashboard sections available', async () => {
    await TestBed.configureTestingModule({
      imports: [AppComponent],
      providers: [
        { provide: ReportDataService, useValue: { load: vi.fn(async () => manifest) } },
        {
          provide: DashboardDataService,
          useValue: { load: vi.fn(async () => ({ status: 'loaded', report: GREEN_DASHBOARD_FIXTURE })) },
        },
      ],
    }).compileComponents();
    const fixture = TestBed.createComponent(AppComponent);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.componentInstance.dashboardState()).toBe('loaded');
    expect(fixture.componentInstance.dashboardReport()).toBe(GREEN_DASHBOARD_FIXTURE);
    const overview = fixture.nativeElement.querySelector(
      '[data-testid="nav-overview"]',
    ) as HTMLButtonElement;
    expect(overview.textContent).not.toContain('unavailable');

    const affected = fixture.nativeElement.querySelector(
      '[data-testid="nav-affected"]',
    ) as HTMLButtonElement;
    affected.click();
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('#dashboard-affected-title')).not.toBeNull();

    const nx = fixture.nativeElement.querySelector('[data-testid="nav-nx"]') as HTMLButtonElement;
    nx.click();
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('ci-dashboard-nx')).not.toBeNull();

    const quality = fixture.nativeElement.querySelector(
      '[data-testid="nav-quality"]',
    ) as HTMLButtonElement;
    quality.click();
    fixture.detectChanges();
    expect(fixture.nativeElement.textContent).toContain(
      'Tests, coverage, Sonar and visual evidence',
    );
  });

  it('reports invalid dashboard data without breaking the screenshot report', async () => {
    await TestBed.configureTestingModule({
      imports: [AppComponent],
      providers: [
        { provide: ReportDataService, useValue: { load: vi.fn(async () => manifest) } },
        {
          provide: DashboardDataService,
          useValue: {
            load: vi.fn(async () => ({ status: 'error', error: 'Invalid CI dashboard report' })),
          },
        },
      ],
    }).compileComponents();
    const fixture = TestBed.createComponent(AppComponent);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.componentInstance.dashboardState()).toBe('error');
    expect(fixture.componentInstance.dashboardError()).toContain('Invalid CI dashboard report');
  });
});
