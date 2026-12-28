import { TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AppComponent } from './app.component';
import { summarizeEntries, type ScreenshotManifest } from './manifest';
import { DashboardDataService } from './dashboard/dashboard-data.service';
import { ReportDataService } from './report-data.service';

const manifest: ScreenshotManifest = {
  schemaVersion: 1,
  generatedAt: '2026-12-25T10:00:00Z',
  baseline: { label: 'nightly baseline' },
  expected: [
    { platform: 'web', app: 'consumer-app', device: 'desktop', state: 'ready', theme: 'light' },
    { platform: 'web', app: 'consumer-app', device: 'desktop', state: 'missing', theme: 'light' },
  ],
  summary: summarizeEntries([
    {
      platform: 'web',
      app: 'consumer-app',
      device: 'desktop',
      state: 'ready',
      status: 'changed',
      images: {
        current: 'images/current/consumer-app/desktop/ready.png',
        previous: 'images/previous/consumer-app/desktop/ready.png',
        diff: 'images/diff/consumer-app/desktop/ready.png',
      },
      diffPixels: 25,
      comparisonPixels: 100,
    },
  ]),
  entries: [
    {
      platform: 'web',
      app: 'consumer-app',
      device: 'desktop',
      state: 'ready',
      status: 'changed',
      images: {
        current: 'images/current/consumer-app/desktop/ready.png',
        previous: 'images/previous/consumer-app/desktop/ready.png',
        diff: 'images/diff/consumer-app/desktop/ready.png',
      },
      diffPixels: 25,
      comparisonPixels: 100,
    },
  ],
};

afterEach(() => {
  window.history.replaceState(null, '', '/');
  TestBed.resetTestingModule();
  vi.restoreAllMocks();
});

describe('AppComponent filtering and coverage integration', () => {
  it('applies metrics and reports expected coverage separately from screenshot entries', async () => {
    await TestBed.configureTestingModule({
      imports: [AppComponent],
      providers: [
        { provide: ReportDataService, useValue: { load: vi.fn(async () => manifest) } },
        {
          provide: DashboardDataService,
          useValue: { load: vi.fn(async () => ({ status: 'missing' as const })) },
        },
      ],
    }).compileComponents();
    const fixture = TestBed.createComponent(AppComponent);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    const element = fixture.nativeElement as HTMLElement;
    expect(element.textContent).toContain('Showing 1 of 1 screenshots');
    expect(element.querySelector('[data-testid="expected-coverage-count"]')?.textContent).toContain(
      '2 scenarios',
    );
    expect(element.querySelector('.matrix-table')).not.toBeNull();

    fixture.componentInstance.updateView('gallery');
    fixture.detectChanges();
    expect(element.textContent).toContain('25 of 100 pixels changed (25.00%)');
    expect(element.querySelectorAll('.entry-card')).toHaveLength(1);

    fixture.componentInstance.updateFilter('status', 'new');
    fixture.detectChanges();
    expect(element.textContent).toContain('Showing 0 of 1 screenshots');
    expect(element.textContent).toContain('No screenshots match the current search and filters');
  });
});
