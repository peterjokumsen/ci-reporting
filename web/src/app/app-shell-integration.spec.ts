import { TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AppComponent } from './app.component';
import { summarizeEntries, type ScreenshotManifest } from './manifest';
import { DashboardDataService } from './dashboard/dashboard-data.service';
import { ReportDataService } from './report-data.service';
import { REPORT_THEME_ATTRIBUTE, REPORT_THEME_STORAGE_KEY } from './report-theme';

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
  localStorage.removeItem(REPORT_THEME_STORAGE_KEY);
  document.documentElement.removeAttribute(REPORT_THEME_ATTRIBUTE);
  document.documentElement.style.colorScheme = '';
});

describe('AppComponent shared shell integration', () => {
  it('renders the application shell, loads the manifest and persists theme selection', async () => {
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
    expect(element.querySelector('ci-app-shell')).not.toBeNull();
    expect(element.querySelector('[data-testid="nav-overview"]')).not.toBeNull();
    expect(element.textContent).toContain('nightly baseline');

    const darkButton = element.querySelector<HTMLButtonElement>('[data-testid="report-theme-dark"]');
    darkButton!.click();
    fixture.detectChanges();

    expect(fixture.componentInstance.themePreference()).toBe('dark');
    expect(document.documentElement.getAttribute(REPORT_THEME_ATTRIBUTE)).toBe('dark');
    expect(localStorage.getItem(REPORT_THEME_STORAGE_KEY)).toBe('dark');
  });
});
