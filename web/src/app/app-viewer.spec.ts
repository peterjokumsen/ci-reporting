import { TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AppComponent } from './app.component';
import { summarizeEntries, type ScreenshotManifest } from './manifest';
import { DashboardDataService } from './dashboard/dashboard-data.service';
import { ReportDataService } from './report-data.service';

const entry = {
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
const manifest: ScreenshotManifest = {
  schemaVersion: 1,
  generatedAt: '2026-12-25T10:00:00Z',
  baseline: { label: 'nightly baseline' },
  summary: summarizeEntries([entry]),
  entries: [entry],
};

async function render() {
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

describe('AppComponent comparison viewer integration', () => {
  it('opens the comparison viewer from a gallery card and closes it', async () => {
    const fixture = await render();
    const element = fixture.nativeElement as HTMLElement;
    const trigger = element.querySelector<HTMLButtonElement>('[data-status="changed"] button');
    trigger!.click();
    fixture.detectChanges();

    expect(element.querySelector('[data-testid="lightbox"]')).not.toBeNull();
    expect(window.location.search).toContain('shot=web%2Fconsumer-app');

    const close = Array.from(
      element.querySelectorAll<HTMLButtonElement>('[data-testid="lightbox"] button'),
    ).find((button) => button.textContent?.trim() === 'Close');
    close!.click();
    fixture.detectChanges();
    expect(element.querySelector('[data-testid="lightbox"]')).toBeNull();
  });
});
