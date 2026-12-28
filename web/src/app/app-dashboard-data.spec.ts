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
  document.title = 'CI Report Dashboard';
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

  it('shows consumer repository identity in the header and document titles for every section', async () => {
    await TestBed.configureTestingModule({
      imports: [AppComponent],
      providers: [
        { provide: ReportDataService, useValue: { load: vi.fn(async () => manifest) } },
        {
          provide: DashboardDataService,
          useValue: {
            load: vi.fn(async () => ({ status: 'loaded', report: GREEN_DASHBOARD_FIXTURE })),
          },
        },
      ],
    }).compileComponents();
    const fixture = TestBed.createComponent(AppComponent);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('h1')?.textContent).toContain('example-org/example-app');
    expect(document.title).toContain('example-org/example-app');
    expect(document.title).toContain('Overview');

    element.querySelector<HTMLButtonElement>('[data-testid="nav-screenshots"]')!.click();
    fixture.detectChanges();
    expect(document.title).toContain('Screenshots · example-org/example-app');
  });

  it('supports long consumer repository names and legacy reports without repository metadata', async () => {
    const longRepository = `owner/${'very-long-repository-name-'.repeat(8)}end`;
    await TestBed.configureTestingModule({
      imports: [AppComponent],
      providers: [
        { provide: ReportDataService, useValue: { load: vi.fn(async () => manifest) } },
        {
          provide: DashboardDataService,
          useValue: {
            load: vi.fn(async () => ({
              status: 'loaded' as const,
              report: { ...GREEN_DASHBOARD_FIXTURE, repository: longRepository },
            })),
          },
        },
      ],
    }).compileComponents();
    const fixture = TestBed.createComponent(AppComponent);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).querySelector('h1')?.textContent).toContain(
      longRepository,
    );
    expect(document.title).toContain(longRepository);

    TestBed.resetTestingModule();
    document.title = 'CI Report Dashboard';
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
    const legacy = TestBed.createComponent(AppComponent);
    legacy.detectChanges();
    await legacy.whenStable();
    legacy.detectChanges();
    const legacyElement = legacy.nativeElement as HTMLElement;
    expect(legacyElement.querySelector('h1')?.textContent).toContain('CI Report Dashboard');
    expect(legacyElement.textContent).not.toContain('ci-reporting');
    expect(document.title).toContain('CI Report Dashboard');
  });

  it('includes consumer identity in document titles for direct screenshot deep links', async () => {
    const shotManifest: ScreenshotManifest = {
      ...manifest,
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
    };
    window.history.replaceState(
      null,
      '',
      '/pr/42/?shot=web%2Fconsumer-app%2Fdesktop%2Fready&mode=side-by-side',
    );
    await TestBed.configureTestingModule({
      imports: [AppComponent],
      providers: [
        { provide: ReportDataService, useValue: { load: vi.fn(async () => shotManifest) } },
        {
          provide: DashboardDataService,
          useValue: {
            load: vi.fn(async () => ({ status: 'loaded', report: GREEN_DASHBOARD_FIXTURE })),
          },
        },
      ],
    }).compileComponents();
    const fixture = TestBed.createComponent(AppComponent);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('[data-testid="lightbox"]')).not.toBeNull();
    expect(document.title).toContain('example-org/example-app');
    expect(document.title).toContain('Screenshots');
  });
});
