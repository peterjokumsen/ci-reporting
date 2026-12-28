import { TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AppComponent } from './app.component';
import { summarizeEntries, type ScreenshotManifest } from './manifest';
import { DashboardDataService } from './dashboard/dashboard-data.service';
import { ReportDataService } from './report-data.service';

const expected = [
  { platform: 'web' as const, app: 'consumer-app', device: 'desktop', state: 'ready', theme: 'light' as const },
  { platform: 'web' as const, app: 'consumer-app', device: 'phone', state: 'ready', theme: 'light' as const },
];

function makeManifest(entries: ScreenshotManifest['entries']): ScreenshotManifest {
  return {
    schemaVersion: 1,
    generatedAt: '2026-12-25T10:00:00Z',
    baseline: { label: 'nightly baseline' },
    summary: summarizeEntries(entries),
    capture: { status: 'succeeded', scope: 'full', complete: true },
    expected,
    entries,
  };
}

async function render(manifest: ScreenshotManifest) {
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
  return fixture;
}

afterEach(() => {
  window.history.replaceState(null, '', '/');
  TestBed.resetTestingModule();
  vi.restoreAllMocks();
});

describe('AppComponent expected coverage matrix rendering', () => {
  it('renders expected-but-missing cells when there are zero captures', async () => {
    const fixture = await render(makeManifest([]));
    const element = fixture.nativeElement as HTMLElement;
    expect(fixture.componentInstance.reportView()).toBe('matrix');
    expect(element.querySelector('.matrix-table')).not.toBeNull();
    expect(element.textContent).toContain('Missing');
    expect(element.querySelector('[data-testid="filter-empty"]')).toBeNull();
  });

  it('keeps missing expected cells visible when status filters match no captures', async () => {
    const manifest = makeManifest([
      {
        platform: 'web',
        app: 'consumer-app',
        device: 'desktop',
        state: 'ready',
        status: 'unchanged',
        images: { current: 'images/current/consumer-app/desktop/ready.png' },
      },
    ]);
    const fixture = await render(manifest);
    fixture.componentInstance.updateFilter('status', 'changed');
    fixture.detectChanges();

    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('.matrix-table')).not.toBeNull();
    expect(element.textContent).toContain('Missing');
    expect(element.querySelector('[data-testid="filter-empty"]')).toBeNull();
    expect(element.querySelectorAll('button.matrix-cell')).toHaveLength(0);
  });
});
