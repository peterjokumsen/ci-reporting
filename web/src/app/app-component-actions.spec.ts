import { TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AppComponent } from './app.component';
import { summarizeEntries, type ScreenshotManifest } from './manifest';
import { ReportDataService } from './report-data.service';
import { REPORT_THEME_ATTRIBUTE, REPORT_THEME_STORAGE_KEY } from './report-theme';

const changed = {
  platform: 'web' as const,
  app: 'consumer-app',
  device: 'desktop',
  state: 'ready',
  status: 'changed' as const,
  images: {
    current: 'images/current/consumer-app/desktop/ready.png',
    previous: 'images/previous/consumer-app/desktop/ready.png',
    diff: 'images/diff/consumer-app/desktop/ready.png',
  },
  diffPixels: 25,
  comparisonPixels: 100,
};
const unchanged = {
  platform: 'web' as const,
  app: 'consumer-app',
  device: 'phone',
  state: 'ready-dark',
  status: 'unchanged' as const,
  images: { current: 'images/current/consumer-app/phone/ready-dark.png' },
};
const manifest: ScreenshotManifest = {
  schemaVersion: 1,
  generatedAt: '2026-12-25T10:00:00Z',
  baseline: { label: 'nightly baseline' },
  current: {
    runId: 7,
    commit: 'abc1234',
    branch: 'feature/test',
    pullRequest: 42,
  },
  capture: { status: 'succeeded', scope: 'full', complete: true },
  expected: [
    { platform: 'web', app: 'consumer-app', device: 'desktop', state: 'ready', theme: 'light' },
    {
      platform: 'web',
      app: 'consumer-app',
      device: 'tablet',
      state: 'missing',
      theme: 'dark',
      outcome: 'not-applicable',
    },
  ],
  summary: summarizeEntries([changed, unchanged]),
  entries: [changed, unchanged],
};

async function render(
  load: () => Promise<ScreenshotManifest> = async () => manifest,
): Promise<AppComponent> {
  TestBed.resetTestingModule();
  await TestBed.configureTestingModule({
    imports: [AppComponent],
    providers: [{ provide: ReportDataService, useValue: { load: vi.fn(load) } }],
  }).compileComponents();
  const fixture = TestBed.createComponent(AppComponent);
  fixture.detectChanges();
  await fixture.whenStable();
  fixture.detectChanges();
  return fixture.componentInstance;
}

afterEach(() => {
  window.history.replaceState(null, '', '/');
  TestBed.resetTestingModule();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.removeItem(REPORT_THEME_STORAGE_KEY);
  document.documentElement.removeAttribute(REPORT_THEME_ATTRIBUTE);
  document.documentElement.style.colorScheme = '';
});

describe('AppComponent filter action integration', () => {
  it('updates, toggles and clears every filter field', async () => {
    const component = await render();

    component.selectSection('nx');
    expect(component.activeSection()).toBe('nx');
    component.setThemePreference('dark');
    expect(component.themePreference()).toBe('dark');

    for (const [field, value] of [
      ['platform', 'web'],
      ['app', 'consumer-app'],
      ['device', 'desktop'],
      ['state', 'ready'],
      ['theme', 'dark'],
      ['status', 'changed'],
    ] as const) {
      component.state.updateFilter(field, value);
      expect(component.state.hasActiveFilters()).toBe(true);
      component.state.updateFilter(field, 'all');
    }
    expect(component.state.filters()).toMatchObject({
      platforms: [],
      apps: [],
      devices: [],
      states: [],
      themes: [],
      statuses: [],
    });

    for (const [field, value] of [
      ['platform', 'web'],
      ['app', 'consumer-app'],
      ['device', 'desktop'],
      ['state', 'ready'],
      ['theme', 'dark'],
      ['status', 'changed'],
    ] as const) {
      component.state.toggleFilter(field, value);
      expect(component.state.hasActiveFilters()).toBe(true);
      component.state.toggleFilter(field, value);
    }
    expect(component.state.hasActiveFilters()).toBe(false);

    component.state.updateSearch('ready');
    expect(component.state.filters().search).toBe('ready');
    component.state.updateSearch('ready');
    component.state.updateSearch('');
    expect(component.state.filters().search).toBe('');

    component.filters.set({
      search: 'x',
      platforms: ['web'],
      apps: ['consumer-app'],
      devices: ['desktop'],
      states: ['ready'],
      themes: ['dark'],
      statuses: ['new'],
    });
    component.state.removeActiveFilter({ field: 'search', value: 'x', label: 'Search: x' });
    expect(component.state.filters().search).toBe('');
    for (const [field, value] of [
      ['platform', 'web'],
      ['app', 'consumer-app'],
      ['device', 'desktop'],
      ['state', 'ready'],
      ['theme', 'dark'],
      ['status', 'new'],
    ] as const) {
      component.state.removeActiveFilter({ field, value, label: `${field}: ${value}` });
    }
    expect(component.state.filters()).toMatchObject({
      platforms: [],
      apps: [],
      devices: [],
      states: [],
      themes: [],
      statuses: [],
    });

    component.state.toggleStatusFilter('changed');
    expect(component.state.filters().statuses).toEqual(['changed']);
    component.state.toggleStatusFilter('changed');
    expect(component.state.filters().statuses).toEqual([]);
    component.state.toggleStatusFilter('new');
    component.state.selectTotalFilter();
    expect(component.state.filters().statuses).toEqual([]);

    component.updateSort('largest-change');
    expect(component.state.sortKey()).toBe('largest-change');
    component.updateSort('not-a-sort');
    expect(component.state.sortKey()).toBe('largest-change');
    component.updateView('changes');
    expect(component.state.reportView()).toBe('changes');
    component.updateView('not-a-view');
    expect(component.state.reportView()).toBe('changes');
    component.resetFilters();
    expect(component.state.filters().search).toBe('');
  });

  it('restores URL notices, reports load failures and copies filtered links', async () => {
    window.history.replaceState(null, '', '/?status=weird');
    const component = await render();
    expect(component.state.urlNotices().length).toBeGreaterThan(0);

    const writeText = vi.fn().mockResolvedValue(undefined);
    const originalClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    try {
      await component.copyFilteredViewLink();
      expect(writeText).toHaveBeenCalledTimes(1);
      expect(component.state.copyStatus()).toContain('View link copied');
      expect(component.state.copyFallbackUrl()).toBeNull();
    } finally {
      if (originalClipboard) {
        Object.defineProperty(navigator, 'clipboard', originalClipboard);
      } else {
        delete (navigator as unknown as { clipboard?: unknown }).clipboard;
      }
    }
    await component.copyFilteredViewLink();
    expect(component.state.copyStatus()).toContain('Copy unavailable');
    expect(component.state.copyFallbackUrl()).toContain('/');

    const errorComponent = await render(async () => {
      throw new Error('manifest unavailable');
    });
    expect(errorComponent.error()).toBe('manifest unavailable');
    const stringError = await render(async () => {
      throw 'plain failure';
    });
    expect(stringError.error()).toBe('Could not load screenshot manifest.');
  });
});
