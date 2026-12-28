import { describe, expect, it } from 'vitest';
import type { ExpectedScreenshotScenario, ScreenshotManifestEntry } from './manifest';
import {
  activeFilterChips,
  defaultFilters,
  entryTheme,
  filterEntries,
  filterOptions,
  filteredAppCounts,
  groupEntries,
  groupEntriesByApp,
  hasActiveFilters,
  matchesFilters,
  matchesSearch,
  matchesStatus,
  resolveEntryTheme,
} from './report-filters';

const entries: ScreenshotManifestEntry[] = [
  {
    platform: 'web',
    app: 'consumer-dashboard',
    device: 'pixel-7',
    state: 'error',
    status: 'removed',
    images: { previous: 'images/previous/consumer-dashboard/pixel-7/error.png' },
  },
  {
    platform: 'web',
    app: 'consumer-dashboard',
    device: 'desktop-chrome',
    state: 'populated',
    status: 'changed',
    images: {
      current: 'images/current/consumer-dashboard/desktop-chrome/populated.png',
      previous: 'images/previous/consumer-dashboard/desktop-chrome/populated.png',
      diff: 'images/diff/consumer-dashboard/desktop-chrome/populated.png',
    },
    diffPixels: 10,
    comparisonPixels: 100,
  },
  {
    platform: 'web',
    app: 'consumer-shell',
    device: 'desktop-chrome',
    state: 'populated',
    status: 'unchanged',
    images: { current: 'images/current/consumer-shell/desktop-chrome/populated.png' },
  },
  {
    platform: 'mobile',
    app: 'mobile-app',
    device: 'iphone-15',
    state: 'ready',
    status: 'new',
    images: { current: 'images/current/mobile-app/iphone-15/ready.png' },
  },
];

describe('report filters', () => {
  it('matches status filters including multi-select and changed/new/removed only', () => {
    expect(matchesStatus('unchanged', [])).toBe(true);
    expect(matchesStatus('unchanged', ['changed', 'new', 'removed'])).toBe(false);
    expect(matchesStatus('new', ['changed', 'new', 'removed'])).toBe(true);
    expect(matchesStatus('changed', ['changed'])).toBe(true);
    expect(matchesStatus('changed', ['removed'])).toBe(false);
  });

  it('filters by every dimension with multi-select OR within fields and AND across fields', () => {
    expect(filterEntries(entries, defaultFilters())).toHaveLength(4);
    expect(
      filterEntries(entries, { ...defaultFilters(), platforms: ['mobile'] }).map(
        (entry) => entry.app,
      ),
    ).toEqual(['mobile-app']);
    expect(
      filterEntries(entries, { ...defaultFilters(), platforms: ['web', 'mobile'] }),
    ).toHaveLength(4);
    expect(
      filterEntries(entries, { ...defaultFilters(), apps: ['mobile-app', 'consumer-shell'] }).map(
        (entry) => entry.app,
      ),
    ).toEqual(['consumer-shell', 'mobile-app']);
    expect(
      filterEntries(entries, {
        ...defaultFilters(),
        devices: ['desktop-chrome'],
        statuses: ['changed', 'unchanged'],
      }).map((entry) => `${entry.app}/${entry.status}`),
    ).toEqual(['consumer-dashboard/changed', 'consumer-shell/unchanged']);
    expect(
      filterEntries(entries, { ...defaultFilters(), states: ['populated', 'error'] }).map(
        (entry) => entry.state,
      ),
    ).toEqual(['error', 'populated', 'populated']);
    expect(
      filterEntries(entries, { ...defaultFilters(), statuses: ['changed', 'new', 'removed'] }).map(
        (entry) => entry.status,
      ),
    ).toEqual(['removed', 'changed', 'new']);
  });

  it('applies search terms as AND within matching identity fields, combined with filters', () => {
    expect(matchesSearch(entries[1], 'consumer-dashboard')).toBe(true);
    expect(matchesSearch(entries[1], 'DESKTOP populated')).toBe(true);
    expect(matchesSearch(entries[1], 'consumer-dashboard/desktop-chrome/populated')).toBe(true);
    expect(matchesSearch(entries[1], 'consumer-dashboard mobile')).toBe(false);
    expect(
      filterEntries(entries, { ...defaultFilters(), search: 'desktop populated' }).map(
        (entry) => entry.app,
      ),
    ).toEqual(['consumer-dashboard', 'consumer-shell']);
    expect(
      filterEntries(entries, { ...defaultFilters(), search: '  ' }).map((entry) => entry.app),
    ).toEqual(['consumer-dashboard', 'consumer-dashboard', 'consumer-shell', 'mobile-app']);
    expect(matchesFilters(entries[3], { ...defaultFilters(), search: 'mobile' })).toBe(true);
  });

  it('groups sorted entries by platform, app, device and application', () => {
    const groups = groupEntries(entries);

    expect(
      groups.map(
        (group) => `${group.platform}/${group.app}/${group.device}/${group.entries.length}`,
      ),
    ).toEqual([
      'mobile/mobile-app/iphone-15/1',
      'web/consumer-dashboard/desktop-chrome/1',
      'web/consumer-dashboard/pixel-7/1',
      'web/consumer-shell/desktop-chrome/1',
    ]);

    const appGroups = groupEntriesByApp([entries[1], entries[2], entries[0], entries[3]]);
    expect(
      appGroups.map((group) => [
        group.platform,
        group.app,
        group.entries.length,
        group.devices.map((device) => `${device.device}:${device.entries.length}`),
      ]),
    ).toEqual([
      ['web', 'consumer-dashboard', 2, ['desktop-chrome:1', 'pixel-7:1']],
      ['web', 'consumer-shell', 1, ['desktop-chrome:1']],
      ['mobile', 'mobile-app', 1, ['iphone-15:1']],
    ]);
  });

  it('derives screenshot content theme from metadata first and legacy state suffix fallback', () => {
    const dark = {
      ...entries[2],
      app: 'consumer-dashboard',
      device: 'desktop-chrome',
      state: 'populated-dark',
    };
    expect(entryTheme(dark)).toBe('dark');
    expect(entryTheme(entries[2])).toBe('light');

    const expected: ExpectedScreenshotScenario[] = [
      {
        platform: 'web',
        app: 'consumer-shell',
        device: 'desktop-chrome',
        state: 'populated',
        theme: 'dark',
      },
    ];
    expect(resolveEntryTheme(entries[2], expected)).toBe('dark');
    expect(resolveEntryTheme(dark, expected)).toBe('dark');
    expect(resolveEntryTheme(dark)).toBe('dark');
    expect(
      resolveEntryTheme(dark, [
        {
          platform: 'web',
          app: 'consumer-dashboard',
          device: 'desktop-chrome',
          state: 'populated-dark',
          theme: 'light',
        },
      ]),
    ).toBe('light');

    expect(
      filterEntries([...entries, dark], { ...defaultFilters(), themes: ['dark'] }, expected).map(
        (entry) => entry.state,
      ),
    ).toEqual(['populated', 'populated-dark']);
    expect(
      filterEntries([...entries, dark], { ...defaultFilters(), themes: ['light'] }).map(
        (entry) => entry.state,
      ),
    ).toEqual(['error', 'populated', 'populated', 'ready']);
    expect(filterOptions(entries, expected).themes).toEqual(['dark', 'light']);
  });

  it('returns sorted unique filter options, active chips and app counts', () => {
    expect(filterOptions(entries)).toEqual({
      platforms: ['mobile', 'web'],
      apps: ['consumer-dashboard', 'consumer-shell', 'mobile-app'],
      devices: ['desktop-chrome', 'iphone-15', 'pixel-7'],
      states: ['error', 'populated', 'ready'],
      themes: ['light'],
    });
    expect(hasActiveFilters(defaultFilters())).toBe(false);
    const active = {
      ...defaultFilters(),
      search: 'potato',
      platforms: ['web'],
      themes: ['light' as const],
      statuses: ['changed' as const],
    };
    expect(hasActiveFilters(active)).toBe(true);
    expect(activeFilterChips(active)).toEqual([
      { field: 'search', value: 'potato', label: 'Search: potato' },
      { field: 'platform', value: 'web', label: 'Platform: web' },
      { field: 'theme', value: 'light', label: 'Screenshot theme: light' },
      { field: 'status', value: 'changed', label: 'Status: changed' },
    ]);
    expect(filteredAppCounts(entries, { ...defaultFilters(), apps: ['consumer-shell'] })).toEqual([
      { platform: 'mobile', app: 'mobile-app', count: 1 },
      { platform: 'web', app: 'consumer-dashboard', count: 2 },
      { platform: 'web', app: 'consumer-shell', count: 1 },
    ]);
  });
});
