import { ComponentFixture, TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AppComponent } from './app.component';
import { DashboardDataService } from './dashboard/dashboard-data.service';
import { GREEN_DASHBOARD_FIXTURE, NO_SCREENSHOT_DASHBOARD_FIXTURE } from './dashboard/fixtures';
import { summarizeEntries, type ScreenshotManifest, type ScreenshotManifestEntry } from './manifest';
import { ReportDataService } from './report-data.service';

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

const manifest: ScreenshotManifest = {
  schemaVersion: 1,
  generatedAt: '2026-12-25T10:00:00Z',
  baseline: { label: 'nightly baseline' },
  summary: summarizeEntries([changed]),
  entries: [changed],
};

type DashboardLoad = Awaited<ReturnType<DashboardDataService['load']>>;

async function settle(fixture: ComponentFixture<AppComponent>): Promise<void> {
  await fixture.whenStable();
  await Promise.resolve();
  await Promise.resolve();
  fixture.detectChanges();
  await fixture.whenStable();
  fixture.detectChanges();
}

async function render(options: {
  url?: string;
  dashboard?: DashboardLoad;
  manifestLoad?: () => Promise<ScreenshotManifest>;
} = {}): Promise<ComponentFixture<AppComponent>> {
  if (options.url) {
    window.history.replaceState(null, '', options.url);
  }
  await TestBed.configureTestingModule({
    imports: [AppComponent],
    providers: [
      {
        provide: ReportDataService,
        useValue: { load: vi.fn(options.manifestLoad ?? (async () => manifest)) },
      },
      {
        provide: DashboardDataService,
        useValue: {
          load: vi.fn(
            async () => options.dashboard ?? ({ status: 'loaded', report: GREEN_DASHBOARD_FIXTURE } as const),
          ),
        },
      },
    ],
  }).compileComponents();
  const fixture = TestBed.createComponent(AppComponent);
  fixture.detectChanges();
  await settle(fixture);
  return fixture;
}

afterEach(() => {
  window.history.replaceState(null, '', '/');
  document.title = 'CI Report Dashboard';
  TestBed.resetTestingModule();
  vi.restoreAllMocks();
});

describe('AppComponent navigation and URL deep links', () => {
  it('restores dashboard section and screenshot URL state from a shareable link', async () => {
    const fixture = await render({
      url: '/ci-reporting/pr/42/?section=quality&view=changes&status=changed&sort=largest-change&app=consumer-app',
    });
    const element = fixture.nativeElement as HTMLElement;
    expect(fixture.componentInstance.activeSection()).toBe('quality');
    expect(element.querySelector('#dashboard-quality-title')).not.toBeNull();
    expect(
      element.querySelector('[data-testid="nav-quality"]')?.getAttribute('aria-current'),
    ).toBe('page');
    expect(element.querySelector('[data-testid="nav-overview"]')?.getAttribute('aria-current')).toBeNull();
    expect(document.title).toContain('Tests & quality · example-org/example-app');
    expect(fixture.componentInstance.state.filters()).toMatchObject({
      apps: ['consumer-app'],
      statuses: ['changed'],
    });
    expect(fixture.componentInstance.state.reportView()).toBe('changes');
    expect(fixture.componentInstance.state.sortKey()).toBe('largest-change');
    expect(window.location.search).toContain('section=quality');
    expect(window.location.search).toContain('view=changes');
  });

  it('pushes section changes with history support and preserves other URL state', async () => {
    const fixture = await render({ url: '/pr/42/?view=matrix&status=changed' });
    const pushSpy = vi.spyOn(window.history, 'pushState');
    fixture.componentInstance.selectSection('quality');
    fixture.detectChanges();
    expect(pushSpy).toHaveBeenCalled();
    expect(new URLSearchParams(window.location.search).get('section')).toBe('quality');
    expect(new URLSearchParams(window.location.search).get('view')).toBe('matrix');
    expect(new URLSearchParams(window.location.search).get('status')).toBe('changed');
    expect(document.title).toContain('Tests & quality');

    fixture.componentInstance.selectSection('screenshots');
    fixture.detectChanges();
    expect(new URLSearchParams(window.location.search).get('section')).toBe('screenshots');
    expect(fixture.componentInstance.activeSection()).toBe('screenshots');
    expect(document.title).toContain('Screenshots');
  });

  it('restores section selection on browser back and forward popstate events', async () => {
    const fixture = await render({ url: '/pr/42/?section=quality&view=changes' });
    expect(fixture.componentInstance.activeSection()).toBe('quality');

    window.history.pushState(null, '', '/pr/42/?section=screenshots&view=matrix&status=changed');
    window.dispatchEvent(new PopStateEvent('popstate'));
    fixture.detectChanges();
    expect(fixture.componentInstance.activeSection()).toBe('screenshots');
    expect(fixture.componentInstance.state.reportView()).toBe('matrix');
    expect(fixture.componentInstance.state.filters().statuses).toEqual(['changed']);

    window.history.pushState(null, '', '/pr/42/?view=changes');
    window.dispatchEvent(new PopStateEvent('popstate'));
    fixture.detectChanges();
    expect(fixture.componentInstance.activeSection()).toBe('overview');
    expect(fixture.componentInstance.state.reportView()).toBe('changes');
  });

  it('falls back from an invalid section without losing valid screenshot state', async () => {
    const fixture = await render({
      url: '/pr/42/?section=bogus&view=matrix&status=changed&sort=largest-change',
    });
    const element = fixture.nativeElement as HTMLElement;
    expect(fixture.componentInstance.activeSection()).toBe('overview');
    expect(element.querySelector('#dashboard-overview-title')).not.toBeNull();
    expect(element.querySelector('[data-testid="navigation-notices"]')?.textContent).toContain(
      'Unknown section "bogus" was ignored; showing Overview.',
    );
    expect(new URLSearchParams(window.location.search).get('section')).toBe('overview');
    expect(new URLSearchParams(window.location.search).get('view')).toBe('matrix');
    expect(new URLSearchParams(window.location.search).get('status')).toBe('changed');
    expect(new URLSearchParams(window.location.search).get('sort')).toBe('largest-change');
    expect(fixture.componentInstance.state.reportView()).toBe('matrix');
    expect(fixture.componentInstance.state.filters().statuses).toEqual(['changed']);
  });

  it('falls back from unavailable dashboard sections on legacy reports and preserves state', async () => {
    const fixture = await render({
      url: '/pr/42/?section=quality&view=changes&status=changed',
      dashboard: { status: 'missing' },
    });
    const element = fixture.nativeElement as HTMLElement;
    expect(fixture.componentInstance.activeSection()).toBe('screenshots');
    expect(element.querySelector('.entry-card')).not.toBeNull();
    expect(element.querySelector('[data-testid="navigation-notices"]')?.textContent).toContain(
      'Tests & quality is unavailable in this report; showing Screenshots.',
    );
    expect(new URLSearchParams(window.location.search).get('section')).toBe('screenshots');
    expect(fixture.componentInstance.state.reportView()).toBe('changes');
    expect(fixture.componentInstance.state.filters().statuses).toEqual(['changed']);
  });

  it('falls back from unavailable screenshots on dashboard-only reports', async () => {
    const fixture = await render({
      url: '/pr/42/?section=screenshots&view=matrix',
      dashboard: { status: 'loaded', report: NO_SCREENSHOT_DASHBOARD_FIXTURE },
      manifestLoad: async () => {
        throw new Error('Could not load screenshot manifest (404).');
      },
    });
    const element = fixture.nativeElement as HTMLElement;
    expect(fixture.componentInstance.activeSection()).toBe('overview');
    expect(element.querySelector('#dashboard-overview-title')).not.toBeNull();
    expect(element.querySelector('[data-testid="navigation-notices"]')?.textContent).toContain(
      'Screenshots is unavailable in this report; showing Overview.',
    );
    expect(new URLSearchParams(window.location.search).get('section')).toBe('overview');
    expect(new URLSearchParams(window.location.search).get('view')).toBe('matrix');
  });

  it('keeps the active section when copying a filtered view link and preserves the index link', async () => {
    const fixture = await render({
      url: '/ci-reporting/pr/42/?section=screenshots&view=changes&status=changed',
    });
    const element = fixture.nativeElement as HTMLElement;
    const indexLink = element.querySelector<HTMLAnchorElement>('[data-testid="report-index-link"]');
    expect(indexLink?.getAttribute('href')).toBe('/ci-reporting/');

    const writeText = vi.fn().mockResolvedValue(undefined);
    const originalClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    try {
      await fixture.componentInstance.copyFilteredViewLink();
      const copied = new URL(String(writeText.mock.calls[0][0]));
      expect(copied.searchParams.get('section')).toBe('screenshots');
      expect(copied.searchParams.get('view')).toBe('changes');
      expect(copied.searchParams.get('status')).toBe('changed');
    } finally {
      if (originalClipboard) {
        Object.defineProperty(navigator, 'clipboard', originalClipboard);
      } else {
        delete (navigator as unknown as { clipboard?: unknown }).clipboard;
      }
    }
  });

  it('does not fabricate a report index link for standalone reports', async () => {
    const fixture = await render({ url: '/standalone/report/?section=screenshots' });
    expect(
      (fixture.nativeElement as HTMLElement).querySelector('[data-testid="report-index-link"]'),
    ).toBeNull();
  });

  it('resolves the report index link for nightly and PR reports under a base path', async () => {
    const nightly = await render({ url: '/ci-reporting/nightly/?section=overview' });
    expect(
      (nightly.nativeElement as HTMLElement)
        .querySelector('[data-testid="report-index-link"]')
        ?.getAttribute('href'),
    ).toBe('/ci-reporting/');
    TestBed.resetTestingModule();
    window.history.replaceState(null, '', '/ci-reporting/pr/42/?section=overview');
    const pr = await render({ url: '/ci-reporting/pr/42/?section=overview' });
    expect(
      (pr.nativeElement as HTMLElement).querySelector('[data-testid="report-index-link"]')?.getAttribute('href'),
    ).toBe('/ci-reporting/');
  });
});
