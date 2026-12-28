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

describe('AppComponent shareable URL state', () => {
  it('restores filters, sort and view from the URL and pushes updates', async () => {
    window.history.replaceState(
      null,
      '',
      '/pr/42/?app=consumer-app&status=changed&sort=largest-change&view=changes',
    );
    const pushSpy = vi.spyOn(window.history, 'pushState');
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

    expect(fixture.componentInstance.filters()).toMatchObject({
      apps: ['consumer-app'],
      statuses: ['changed'],
    });
    expect(fixture.componentInstance.sortKey()).toBe('largest-change');
    expect(fixture.componentInstance.reportView()).toBe('changes');

    fixture.componentInstance.updateFilter('app', 'other-app');
    expect(pushSpy).toHaveBeenCalled();
    expect(window.location.search).toContain('app=other-app');
  });
});
