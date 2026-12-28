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
import type { ScreenshotManifest, ScreenshotStatus } from './manifest';
import { ReportDataService } from './report-data.service';
import { ReportFilterToolbarComponent } from './report-filter-toolbar.component';
import { ReportGalleryComponent } from './report-gallery.component';
import {
  activeFilterChips,
  defaultFilters,
  filterEntries,
  filterOptions,
  filteredAppCounts,
  groupEntries,
  groupEntriesByApp,
  hasActiveFilters,
  type ActiveFilterChip,
  type FilterField,
  type ReportFilters,
} from './report-filters';
import { ReportHeaderComponent } from './report-header.component';
import { buildMatrixGroups, isMatrixSuitable } from './report-matrix';
import { ReportMatrixComponent } from './report-matrix.component';
import { sortEntries, type ReportSortKey } from './report-metrics';
import { ReportOverviewComponent } from './report-overview.component';
import { resolveReportOverview } from './report-provenance';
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
  imports: [
    AppShellComponent,
    ReportFilterToolbarComponent,
    ReportGalleryComponent,
    ReportHeaderComponent,
    ReportMatrixComponent,
    ReportOverviewComponent,
  ],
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
  readonly copyStatus = signal<string | null>(null);
  readonly copyFallbackUrl = signal<string | null>(null);
  readonly collapsedGroups = signal<ReadonlySet<string>>(new Set());
  readonly showUnchangedInChanges = signal(false);

  readonly entries = computed(() => this.manifest()?.entries ?? []);
  readonly summary = computed(() => this.manifest()?.summary ?? null);
  readonly overview = computed(() => {
    const current = this.manifest();
    return current ? resolveReportOverview(current) : null;
  });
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
  readonly changeEntries = computed(() =>
    this.sortedEntries().filter((entry) => entry.status !== 'unchanged'),
  );
  readonly unchangedEntries = computed(() =>
    this.sortedEntries().filter((entry) => entry.status === 'unchanged'),
  );
  readonly viewEntries = computed(() =>
    this.reportView() === 'changes' && !this.showUnchangedInChanges()
      ? this.changeEntries()
      : this.sortedEntries(),
  );
  readonly orderedGalleryEntries = computed(() => {
    if (this.sortKey() !== 'default') return this.viewEntries();
    return groupEntries(this.viewEntries()).flatMap((group) => group.entries);
  });
  readonly galleryGroups = computed(() => groupEntriesByApp(this.orderedGalleryEntries()));
  readonly matrixAvailable = computed(() => isMatrixSuitable(this.manifest()));
  readonly matrixGroups = computed(() => {
    const manifest = this.manifest();
    return manifest ? buildMatrixGroups(manifest, this.filters()) : [];
  });
  readonly appCounts = computed(() =>
    filteredAppCounts(this.entries(), this.filters(), this.manifest()?.expected),
  );
  readonly activeChips = computed(() => activeFilterChips(this.filters()));
  readonly hasActiveFilters = computed(() => hasActiveFilters(this.filters()));
  readonly runContextLabel = computed(() => {
    const returnValue = this.manifest()?.current ?? this.manifest()?.capture?.run ?? null;
    const parts: string[] = [];
    if (returnValue?.runId !== undefined) parts.push(`run ${returnValue.runId}`);
    if (returnValue?.commit) parts.push(`commit ${returnValue.commit}`);
    if (returnValue?.branch) parts.push(`ref ${returnValue.branch}`);
    if (returnValue?.pullRequest) parts.push(`PR #${returnValue.pullRequest}`);
    return parts.length > 0 ? parts.join(' · ') : 'run/commit context unavailable';
  });
  readonly showShellThemeControl = computed(() => !this.manifest());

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

  toggleFilter(field: FilterField, value: string): void {
    this.filters.update((current) => {
      switch (field) {
        case 'platform':
          return { ...current, platforms: this.toggleValue(current.platforms, value) };
        case 'app':
          return { ...current, apps: this.toggleValue(current.apps, value) };
        case 'device':
          return { ...current, devices: this.toggleValue(current.devices, value) };
        case 'state':
          return { ...current, states: this.toggleValue(current.states, value) };
        case 'theme':
          return {
            ...current,
            themes: this.toggleValue(current.themes, value as ReportFilters['themes'][number]),
          };
        case 'status':
          return {
            ...current,
            statuses: this.toggleValue(current.statuses, value as ScreenshotStatus),
          };
      }
    });
    this.syncUrl('push');
  }

  updateSearch(value: string): void {
    this.filters.update((current) => ({ ...current, search: value }));
    this.syncUrl('replace');
  }

  removeActiveFilter(chip: ActiveFilterChip): void {
    this.filters.update((current) => {
      if (chip.field === 'search') return { ...current, search: '' };
      const remove = <T extends string>(values: readonly T[]): T[] =>
        values.filter((value) => value !== chip.value);
      switch (chip.field) {
        case 'platform':
          return { ...current, platforms: remove(current.platforms) };
        case 'app':
          return { ...current, apps: remove(current.apps) };
        case 'device':
          return { ...current, devices: remove(current.devices) };
        case 'state':
          return { ...current, states: remove(current.states) };
        case 'theme':
          return { ...current, themes: remove(current.themes) };
        case 'status':
          return { ...current, statuses: remove(current.statuses) };
      }
    });
    this.syncUrl('push');
  }

  toggleStatusFilter(status: ScreenshotStatus): void {
    this.filters.update((current) => {
      const onlySelected = current.statuses.length === 1 && current.statuses[0] === status;
      return { ...current, statuses: onlySelected ? [] : [status] };
    });
    this.syncUrl('push');
  }

  selectTotalFilter(): void {
    this.filters.update((current) => ({ ...current, statuses: [] }));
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

  toggleGroup(platform: string, app: string): void {
    const key = `${platform}/${app}`;
    this.collapsedGroups.update((current) => {
      const next = new Set(current);
      if (next.has(key)) {
        next.delete(key);
      } else {
        next.add(key);
      }
      return next;
    });
  }

  toggleUnchangedInChanges(): void {
    this.showUnchangedInChanges.update((value) => !value);
  }

  openEntry(_entry?: unknown): void {
    // The comparison viewer integration is added in a later stack layer.
  }

  async copyFilteredViewLink(): Promise<void> {
    const url = this.buildShareableUrl();
    try {
      if (typeof navigator === 'undefined' || !navigator.clipboard?.writeText) {
        throw new Error('Clipboard API is unavailable.');
      }
      await navigator.clipboard.writeText(url);
      this.copyStatus.set('View link copied (latest report URL).');
      this.copyFallbackUrl.set(null);
    } catch {
      this.copyStatus.set('Copy unavailable — use this link manually.');
      this.copyFallbackUrl.set(url);
    }
  }

  private toggleValue<T extends string>(values: readonly T[], value: T): T[] {
    return values.includes(value) ? values.filter((item) => item !== value) : [...values, value];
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
    const hasViewParam = new URLSearchParams(window.location.search).has('view');
    const parsed = parseReportUrlState(window.location.search, {
      entries: manifest.entries,
      options: filterOptions(manifest.entries, manifest.expected),
    });
    this.filters.set(parsed.filters);
    this.sortKey.set(parsed.sortKey);
    this.reportView.set(hasViewParam ? parsed.view : this.defaultView());
    this.urlNotices.set(parsed.notices);
  }

  private defaultView(): ReportView {
    return this.matrixAvailable() ? 'matrix' : 'gallery';
  }

  private buildShareableUrl(): string {
    if (typeof window === 'undefined') return '';
    const current = new URL(window.location.href);
    current.search = serializeReportUrlState(
      {
        filters: this.filters(),
        sortKey: this.sortKey(),
        view: this.reportView(),
        screenshot: null,
        viewerMode: null,
      },
      this.defaultView(),
    );
    current.hash = '';
    return current.toString();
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
      this.defaultView(),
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
