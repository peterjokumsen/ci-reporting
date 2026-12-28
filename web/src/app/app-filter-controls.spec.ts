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

describe('AppComponent filter controls integration', () => {
  it('renders header and toolbar and applies search/filter changes', async () => {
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
    expect(element.querySelector('h1')?.textContent).toContain('CI Report Dashboard');
    expect(element.querySelector('#screenshots-section-title')?.textContent).toContain('Screenshots');
    expect(element.querySelector('[data-testid="filter-search"]')).not.toBeNull();

    const search = element.querySelector<HTMLInputElement>('[data-testid="filter-search"]')!;
    search.value = 'does-not-exist';
    search.dispatchEvent(new Event('input'));
    fixture.detectChanges();
    expect(element.querySelector('[data-testid="filter-empty"]')).not.toBeNull();

    element.querySelector<HTMLButtonElement>('[data-testid="filter-empty"] button')!.click();
    fixture.detectChanges();
    expect(fixture.componentInstance.filters().search).toBe('');
    expect(element.querySelector('.entry-card')).not.toBeNull();
  });
});
