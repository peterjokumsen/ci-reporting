import {
  ChangeDetectionStrategy,
  Component,
  OnInit,
  computed,
  inject,
  signal,
} from '@angular/core';
import { AppShellComponent, type DashboardSection } from './app-shell.component';
import { resolveExpectedCoverage } from './expected-coverage';
import type { ScreenshotManifest } from './manifest';
import { ReportDataService } from './report-data.service';
import {
  defaultFilters,
  filterEntries,
  filterOptions,
  type FilterField,
  type ReportFilters,
} from './report-filters';
import { metricLabel, sortEntries, type ReportSortKey } from './report-metrics';
import { ReportOverviewComponent } from './report-overview.component';
import type { ReportThemePreference } from './report-theme';
import { ReportThemeService } from './report-theme.service';
import {
  REPORT_VIEWS,
  parseReportUrlState,
  serializeReportUrlState,
  type ReportView,
} from './report-url';

@Component({
  selector: 'ci-ci-dashboard-root',
  standalone: true,
  imports: [AppShellComponent, ReportOverviewComponent],
  providers: [ReportThemeService],
  templateUrl: './app.component.html',
  styleUrl: './app.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AppComponent implements OnInit {
  readonly theme = inject(ReportThemeService);
  private readonly reportData = inject(ReportDataService);

  readonly themePreference = this.theme.preference;
  readonly activeSection = signal<DashboardSection>('overview');
  readonly manifest = signal<ScreenshotManifest | null>(null);
  readonly loading = signal(true);
  readonly error = signal<string | null>(null);
  readonly filters = signal<ReportFilters>(defaultFilters());
  readonly sortKey = signal<ReportSortKey>('default');
  readonly reportView = signal<ReportView>('gallery');
  readonly urlNotices = signal<readonly string[]>([]);

  readonly entries = computed(() => this.manifest()?.entries ?? []);
  readonly summary = computed(() => this.manifest()?.summary ?? null);
  readonly coverage = computed(() => {
    const current = this.manifest();
    return current ? resolveExpectedCoverage(current) : [];
  });
  readonly missingCoverageCount = computed(
    () =>
      this.coverage().filter(
        (result) =>
          result.outcome !== 'captured' &&
          result.outcome !== 'not-applicable' &&
          result.outcome !== 'unsupported',
      ).length,
  );
  readonly options = computed(() => filterOptions(this.entries(), this.manifest()?.expected));
  readonly filteredEntries = computed(() =>
    filterEntries(this.entries(), this.filters(), this.manifest()?.expected),
  );
  readonly sortedEntries = computed(() => sortEntries(this.filteredEntries(), this.sortKey()));
  readonly metricLabel = metricLabel;

  ngOnInit(): void {
    void this.loadManifest();
  }

  selectSection(section: DashboardSection): void {
    this.activeSection.set(section);
  }

  setThemePreference(preference: ReportThemePreference): void {
    this.theme.setPreference(preference);
  }

  updateFilter(field: FilterField, value: string): void {
    const values = value ? [value] : [];
    this.filters.update((current) => {
      switch (field) {
        case 'platform':
          return { ...current, platforms: values };
        case 'app':
          return { ...current, apps: values };
        case 'device':
          return { ...current, devices: values };
        case 'state':
          return { ...current, states: values };
        case 'theme':
          return { ...current, themes: values as ReportFilters['themes'] };
        case 'status':
          return { ...current, statuses: values as ReportFilters['statuses'] };
      }
    });
    this.syncUrl('push');
  }

  updateSort(value: string): void {
    const allowed = ['default', 'largest-change', 'smallest-change', 'app', 'device', 'status'];
    if (allowed.includes(value)) {
      this.sortKey.set(value as ReportSortKey);
      this.syncUrl('push');
    }
  }

  updateView(value: string): void {
    if ((REPORT_VIEWS as readonly string[]).includes(value)) {
      this.reportView.set(value as ReportView);
      this.syncUrl('push');
    }
  }

  resetFilters(): void {
    this.filters.set(defaultFilters());
    this.syncUrl('push');
  }

  private async loadManifest(): Promise<void> {
    this.loading.set(true);
    this.error.set(null);
    try {
      const manifest = await this.reportData.load();
      this.manifest.set(manifest);
      this.restoreFromLocation();
    } catch (error) {
      this.error.set(
        error instanceof Error ? error.message : 'Could not load screenshot manifest.',
      );
    } finally {
      this.loading.set(false);
    }
  }

  private restoreFromLocation(): void {
    if (typeof window === 'undefined') return;
    const manifest = this.manifest();
    if (!manifest) return;
    const parsed = parseReportUrlState(window.location.search, {
      entries: manifest.entries,
      options: filterOptions(manifest.entries, manifest.expected),
    });
    this.filters.set(parsed.filters);
    this.sortKey.set(parsed.sortKey);
    this.reportView.set(parsed.view);
    this.urlNotices.set(parsed.notices);
  }

  private syncUrl(mode: 'push' | 'replace'): void {
    if (typeof window === 'undefined' || typeof window.history?.pushState !== 'function') return;
    const search = serializeReportUrlState(
      {
        filters: this.filters(),
        sortKey: this.sortKey(),
        view: this.reportView(),
        screenshot: null,
        viewerMode: null,
      },
      'gallery',
    );
    if (window.location.search === search) return;
    const url = new URL(window.location.href);
    url.search = search;
    url.hash = '';
    const target = `${url.pathname}${url.search}`;
    if (mode === 'push') {
      window.history.pushState(null, '', target);
    } else {
      window.history.replaceState(null, '', target);
    }
    this.urlNotices.set([]);
  }
}
