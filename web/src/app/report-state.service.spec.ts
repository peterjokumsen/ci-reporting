import { TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  summarizeEntries,
  type ScreenshotManifest,
  type ScreenshotManifestEntry,
} from './manifest';
import { ReportDataService } from './report-data.service';
import { ReportStateService } from './report-state.service';

const changed: ScreenshotManifestEntry = {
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
};
const unchanged: ScreenshotManifestEntry = {
  platform: 'web',
  app: 'other-app',
  device: 'phone',
  state: 'ready-dark',
  status: 'unchanged',
  images: { current: 'images/current/other-app/phone/ready-dark.png' },
};
const added: ScreenshotManifestEntry = {
  platform: 'web',
  app: 'consumer-app',
  device: 'phone',
  state: 'added',
  status: 'new',
  images: { current: 'images/current/consumer-app/phone/added.png' },
};

function makeManifest(overrides: Partial<ScreenshotManifest> = {}): ScreenshotManifest {
  const entries = overrides.entries ?? [changed, unchanged, added];
  return {
    schemaVersion: 1,
    generatedAt: '2026-12-25T10:00:00Z',
    baseline: { label: 'nightly baseline' },
    summary: summarizeEntries(entries),
    entries,
    ...overrides,
  };
}

function create(
  load: () => Promise<ScreenshotManifest> = async () => makeManifest(),
): ReportStateService {
  TestBed.resetTestingModule();
  TestBed.configureTestingModule({
    providers: [
      ReportStateService,
      { provide: ReportDataService, useValue: { load: vi.fn(load) } },
    ],
  });
  return TestBed.inject(ReportStateService);
}

afterEach(() => {
  window.history.replaceState(null, '', '/');
  TestBed.resetTestingModule();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('ReportStateService data loading', () => {
  it('loads manifests, computes report state and handles optional 404 errors', async () => {
    const service = create();
    await service.load();
    expect(service.manifest()?.entries).toHaveLength(3);
    expect(service.summary().total).toBe(3);
    expect(service.overview()?.baselineLabel).toBe('nightly baseline');
    expect(service.loading()).toBe(false);
    expect(service.error()).toBeNull();
    expect(service.options().apps).toEqual(['consumer-app', 'other-app']);

    const optional = create();
    await optional.loadOptional();
    expect(optional.manifest()).not.toBeNull();

    const missing = create(async () => {
      throw new Error('Could not load screenshot manifest (404).');
    });
    await missing.loadOptional();
    expect(missing.manifest()).toBeNull();
    expect(missing.error()).toBeNull();

    const httpError = create(async () => {
      throw new Error('Could not load screenshot manifest (500).');
    });
    await httpError.loadOptional();
    expect(httpError.error()).toContain('(500)');
    expect(httpError.manifest()).toBeNull();

    const errorMessage = create(async () => {
      throw new Error('network down');
    });
    await errorMessage.load();
    expect(errorMessage.error()).toBe('network down');

    const stringError = create(async () => {
      throw 'offline';
    });
    await stringError.load();
    expect(stringError.error()).toBe('Could not load screenshot manifest.');
  });
});

describe('ReportStateService filters and view state', () => {
  it('handles single and multi-select filters, chips, groups and counts', async () => {
    const service = create();
    await service.load();

    for (const field of ['platform', 'app', 'device', 'state'] as const) {
      service.updateFilter(field, 'value');
      expect(service.hasActiveFilters()).toBe(true);
      service.updateFilter(field, 'all');
    }
    service.updateFilter('theme', 'dark');
    expect(service.filters().themes).toEqual(['dark']);
    service.updateFilter('theme', 'all');
    service.updateFilter('theme', 'invalid');
    expect(service.filters().themes).toEqual([]);
    service.updateFilter('status', 'attention');
    expect(service.filters().statuses).toEqual(['changed', 'new', 'removed']);
    service.updateFilter('status', 'all');
    service.updateFilter('status', 'changed');
    expect(service.filters().statuses).toEqual(['changed']);
    service.updateFilter('status', 'invalid');
    expect(service.filters().statuses).toEqual(['changed']);

    for (const [field, value] of [
      ['platform', 'web'],
      ['app', 'consumer-app'],
      ['device', 'phone'],
      ['state', 'added'],
      ['theme', 'dark'],
      ['status', 'new'],
    ] as const) {
      service.toggleFilter(field, value);
      expect(service.isFilterSelected(field, value)).toBe(true);
      service.toggleFilter(field, value);
      expect(service.isFilterSelected(field, value)).toBe(false);
    }
    service.toggleFilter('theme', 'sepia');
    service.toggleFilter('status', 'bogus');
    expect(service.filters().themes).toEqual([]);
    expect(service.filters().statuses).toEqual(['changed']);

    service.updateSearch('ready');
    expect(service.filters().search).toBe('ready');
    service.removeActiveFilter({ field: 'search', value: 'ready', label: 'Search: ready' });
    expect(service.filters().search).toBe('');

    service.filters.set({
      search: '',
      platforms: ['web'],
      apps: ['consumer-app'],
      devices: ['phone'],
      states: ['added'],
      themes: ['dark'],
      statuses: ['new'],
    });
    for (const [field, value] of [
      ['platform', 'web'],
      ['app', 'consumer-app'],
      ['device', 'phone'],
      ['state', 'added'],
      ['theme', 'dark'],
      ['status', 'new'],
    ] as const) {
      expect(service.isFilterSelected(field, value)).toBe(true);
      expect(service.filterSelectionLabel(field)).toBe(value);
      service.removeActiveFilter({ field, value, label: `${field}: ${value}` });
    }
    expect(service.filterSelectionLabel('platform')).toBe('All');
    service.filters.set({
      search: '',
      platforms: ['web', 'mobile'],
      apps: [],
      devices: [],
      states: [],
      themes: [],
      statuses: [],
    });
    expect(service.filterSelectionLabel('platform')).toBe('2 selected');
    expect(service.appCountForApp('consumer-app')).toBe(2);
    expect(service.activeChips().length).toBeGreaterThan(0);

    service.toggleGroup('web', 'consumer-app');
    expect(service.isGroupCollapsed('web', 'consumer-app')).toBe(true);
    expect(service.collapsedGroups().has('web/consumer-app')).toBe(true);
    service.toggleGroup('web', 'consumer-app');
    expect(service.isGroupCollapsed('web', 'consumer-app')).toBe(false);

    service.toggleUnchangedInChanges();
    expect(service.showUnchangedInChanges()).toBe(true);
    service.resetFilters();
    expect(service.filters()).toMatchObject({ search: '', platforms: [] });

    service.updateSort('largest-change');
    expect(service.sortKey()).toBe('largest-change');
    service.updateSort('default');
    service.updateSort('invalid');
    expect(service.sortKey()).toBe('default');

    service.updateView('changes');
    expect(service.reportView()).toBe('changes');
    service.updateView('gallery');
    service.updateView('matrix');
    service.updateView('bogus');
    expect(service.reportView()).toBe('matrix');
    expect(service.viewLabel('matrix')).toBe('Matrix');
    expect(service.viewLabel('gallery')).toBe('Gallery');
    expect(service.viewLabel('changes')).toBe('Changes');

    service.toggleStatusFilter('changed');
    expect(service.isStatusSelected('changed')).toBe(true);
    expect(service.isTotalSelected()).toBe(false);
    service.toggleStatusFilter('changed');
    expect(service.isStatusSelected('changed')).toBe(false);
    service.toggleStatusFilter('new');
    service.selectTotalFilter();
    expect(service.isTotalSelected()).toBe(true);
    expect(service.sortLabel('largest-change')).toBe('Largest change first');
  });

  it('computes ordered gallery entries and filtered counts for sort and view changes', async () => {
    const service = create();
    await service.load();
    expect(service.displayedCount()).toBe(3);
    expect(service.galleryGroups()).toHaveLength(2);
    expect(service.orderedGalleryEntries().length).toBe(3);
    service.updateSort('app');
    expect(service.orderedGalleryEntries().map((entry) => entry.app)).toEqual([
      'consumer-app',
      'consumer-app',
      'other-app',
    ]);
    service.updateView('changes');
    expect(service.viewEntries()).toHaveLength(2);
    service.toggleUnchangedInChanges();
    expect(service.viewEntries()).toHaveLength(3);
    expect(service.changeEntries()).toHaveLength(2);
    expect(service.unchangedEntries()).toHaveLength(1);
    expect(service.viewerEntries()).toHaveLength(3);
    expect(service.canNavigate()).toBe(true);
    expect(service.viewerIndex()).toBe(-1);
    expect(service.matrixGroups().length).toBe(2);
  });
});

describe('ReportStateService viewer, links and URL state', () => {
  it('opens, navigates, changes modes, closes and copies viewer links', async () => {
    const service = create();
    await service.load();
    service.openEntry(unchanged);
    expect(service.viewerEntry()).toBe(unchanged);
    expect(service.viewerMode()).toBe('current');
    expect(service.viewerIndex()).toBe(1);
    service.stepViewer(1);
    expect(service.viewerEntry()).toBe(added);
    service.stepViewer(-1);
    expect(service.viewerEntry()).toBe(unchanged);

    service.closeViewer();
    expect(service.viewerEntry()).toBeNull();
    service.setViewerMode('overlay');
    service.openEntry(added, 'overlay');
    expect(service.viewerMode()).toBe('current');
    service.openEntry(changed, 'overlay');
    expect(service.viewerMode()).toBe('overlay');
    expect(service.isModeAvailable(changed, 'overlay')).toBe(true);
    service.setViewerMode('diff');
    expect(service.viewerMode()).toBe('diff');
    service.setViewerMode('bogus' as never);
    expect(service.viewerMode()).toBe('diff');
    service.reducedMotion.set(true);
    expect(service.isModeAvailable(changed, 'blink')).toBe(false);
    service.reducedMotion.set(false);

    const writeText = vi.fn().mockResolvedValue(undefined);
    const originalClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    try {
      await service.copyFilteredViewLink();
      expect(writeText).toHaveBeenCalledTimes(1);
      expect(service.copyStatus()).toContain('View link copied');
      await service.copyScreenshotLink();
      expect(writeText).toHaveBeenCalledTimes(2);
      expect(service.copyStatus()).toContain('Screenshot link copied');
    } finally {
      if (originalClipboard) {
        Object.defineProperty(navigator, 'clipboard', originalClipboard);
      } else {
        delete (navigator as unknown as { clipboard?: unknown }).clipboard;
      }
    }
    await service.copyScreenshotLink();
    expect(service.copyStatus()).toContain('Copy unavailable');
    expect(service.copyFallbackUrl()).toContain('shot=');

    service.viewerEntry.set(null);
    await service.copyScreenshotLink();

    window.history.replaceState(null, '', '/');
    const single = create(async () =>
      makeManifest({ entries: [changed], summary: summarizeEntries([changed]) }),
    );
    await single.load();
    single.stepViewer(1);
    expect(single.viewerEntry()).toBeNull();
    single.openEntry(changed);
    single.stepViewer(1);
    expect(single.viewerEntry()).toBe(changed);
    single.stepViewer(-1);
    expect(single.viewerEntry()).toBe(changed);
  });

  it('restores URL state, manages notices, popstate and context labels', async () => {
    const focused = document.createElement('button');
    document.body.appendChild(focused);
    focused.focus();
    window.history.replaceState(
      null,
      '',
      '/pr/42/?status=attention&sort=largest-change&view=changes&shot=web%2Fconsumer-app%2Fdesktop%2Fready&mode=overlay',
    );
    const service = create(async () =>
      makeManifest({
        current: {
          runId: 12,
          commit: 'abc1234',
          branch: 'feature/state',
          pullRequest: 42,
        },
      }),
    );
    await service.load();
    expect(service.filters().statuses).toEqual(['changed', 'new', 'removed']);
    expect(service.sortKey()).toBe('largest-change');
    expect(service.reportView()).toBe('changes');
    expect(service.viewerEntry()).toBe(changed);
    expect(service.viewerMode()).toBe('overlay');
    expect(service.runContextLabel()).toContain('run 12');

    window.history.replaceState(null, '', '/pr/42/?status=new');
    window.dispatchEvent(new PopStateEvent('popstate'));
    expect(service.viewerEntry()).toBeNull();
    expect(service.viewerIndex()).toBe(-1);
    service.destroy();

    const hidden = create();
    window.history.replaceState(
      null,
      '',
      '/pr/42/?status=new&shot=web%2Fconsumer-app%2Fdesktop%2Fready',
    );
    await hidden.load();
    expect(hidden.urlNotices().join(' ')).toContain('hidden by the active filters');

    const unavailableMode = create();
    window.history.replaceState(
      null,
      '',
      '/pr/42/?shot=web%2Fconsumer-app%2Fphone%2Fadded&mode=overlay',
    );
    await unavailableMode.load();
    expect(unavailableMode.urlNotices().join(' ')).toContain('unavailable');
    expect(unavailableMode.viewerEntry()).toBe(added);

    const matrixDefault = create(async () =>
      makeManifest({
        expected: [
          {
            platform: 'web',
            app: 'consumer-app',
            device: 'desktop',
            state: 'ready',
            theme: 'light',
          },
        ],
      }),
    );
    await matrixDefault.load();
    expect(matrixDefault.reportView()).toBe('matrix');
    expect(matrixDefault.matrixGroups().length).toBeGreaterThan(0);

    const noContext = create(async () => makeManifest({ current: undefined }));
    await noContext.load();
    expect(noContext.runContextLabel()).toBe('run/commit context unavailable');

    vi.stubGlobal('matchMedia', vi.fn(() => ({ matches: true, addEventListener: vi.fn(), removeEventListener: vi.fn() })));
    const reduced = create();
    expect(reduced.reducedMotion()).toBe(true);
    service.closeViewer();
    await Promise.resolve();
    expect(document.activeElement).toBe(focused);
    focused.remove();
  });
});

describe('ReportStateService not-compared entries', () => {
  it('keeps not-compared screenshots out of changed counts and exposes them through the collapse toggle', async () => {
    const notCompared: ScreenshotManifestEntry = {
      platform: 'web',
      app: 'beta-app',
      device: 'desktop',
      state: 'ready',
      status: 'not-compared',
      comparisonStatus: 'awaiting-baseline',
      comparisonReason: 'no-prior-baseline',
      images: { current: 'images/current/beta-app/desktop/ready.png' },
    };
    const service = create(async () => makeManifest({ entries: [changed, unchanged, notCompared] }));
    await service.load();
    expect(service.changeEntries().map((entry) => entry.status)).toEqual(['changed']);
    expect(service.unchangedEntries()).toHaveLength(1);
    expect(service.notComparedEntries()).toHaveLength(1);
    expect(service.hiddenNoChangeCount()).toBe(2);
    expect(service.options().apps).toContain('beta-app');
    service.updateFilter('status', 'not-compared');
    expect(service.filteredEntries()).toHaveLength(1);
    expect(service.changeEntries()).toHaveLength(0);
    service.toggleUnchangedInChanges();
    expect(service.showUnchangedInChanges()).toBe(true);
    service.updateView('changes');
    expect(service.viewEntries().map((entry) => entry.status)).toEqual(['not-compared']);
  });
});
