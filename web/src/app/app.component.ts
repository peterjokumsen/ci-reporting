import { ChangeDetectionStrategy, Component, OnInit, computed, inject, signal } from '@angular/core';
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
  readonly options = computed(() =>
    filterOptions(this.entries(), this.manifest()?.expected),
  );
  readonly filteredEntries = computed(() =>
    filterEntries(this.entries(), this.filters(), this.manifest()?.expected),
  );
  readonly sortedEntries = computed(() =>
    sortEntries(this.filteredEntries(), this.sortKey()),
  );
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
  }

  updateSort(value: string): void {
    const allowed: readonly ReportSortKey[] = [
      'default',
      'largest-change',
      'smallest-change',
      'app',
      'device',
      'status',
    ];
    if ((allowed as readonly string[]).includes(value)) {
      this.sortKey.set(value as ReportSortKey);
    }
  }

  resetFilters(): void {
    this.filters.set(defaultFilters());
  }

  private async loadManifest(): Promise<void> {
    this.loading.set(true);
    this.error.set(null);
    try {
      this.manifest.set(await this.reportData.load());
    } catch (error) {
      this.error.set(
        error instanceof Error ? error.message : 'Could not load screenshot manifest.',
      );
    } finally {
      this.loading.set(false);
    }
  }
}
