import {
  ChangeDetectionStrategy,
  Component,
  OnDestroy,
  OnInit,
  computed,
  effect,
  inject,
  signal,
} from '@angular/core';
import { AppShellComponent, type DashboardSection } from './app-shell.component';
import { ComparisonViewerComponent } from './comparison-viewer.component';
import { DashboardAffectedComponent } from './dashboard/dashboard-affected.component';
import { DashboardDataService } from './dashboard/dashboard-data.service';
import { DashboardNxComponent } from './dashboard/dashboard-nx.component';
import { DashboardQualityComponent } from './dashboard/dashboard-quality.component';
import { DashboardOverviewComponent } from './dashboard/dashboard-overview.component';
import { resolveExpectedCoverage } from './expected-coverage';
import { isMatrixSuitable } from './report-matrix';
import { ReportFilterToolbarComponent } from './report-filter-toolbar.component';
import { ReportGalleryComponent } from './report-gallery.component';
import { ReportHeaderComponent } from './report-header.component';
import { ReportMatrixComponent } from './report-matrix.component';
import { ReportOverviewComponent } from './report-overview.component';
import type { DashboardReport } from './dashboard/dashboard-report';
import { ReportStateService } from './report-state.service';
import type { ReportThemePreference } from './report-theme';
import { ReportThemeService } from './report-theme.service';
import type { ViewerMode } from './report-url';

const SECTION_TITLES: Record<DashboardSection, string> = {
  overview: 'Overview',
  affected: 'Affected projects',
  nx: 'Nx execution',
  quality: 'Tests & quality',
  screenshots: 'Screenshots',
};

@Component({
  selector: 'ci-ci-dashboard-root',
  standalone: true,
  imports: [
    AppShellComponent,
    ComparisonViewerComponent,
    DashboardAffectedComponent,
    DashboardNxComponent,
    DashboardOverviewComponent,
    DashboardQualityComponent,
    ReportFilterToolbarComponent,
    ReportGalleryComponent,
    ReportHeaderComponent,
    ReportMatrixComponent,
    ReportOverviewComponent,
  ],
  providers: [ReportStateService, ReportThemeService],
  templateUrl: './app.component.html',
  styleUrl: './app.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AppComponent implements OnInit, OnDestroy {
  readonly state = inject(ReportStateService);
  readonly theme = inject(ReportThemeService);
  private readonly dashboardData = inject(DashboardDataService);

  readonly dashboardReport = signal<DashboardReport | null>(null);
  readonly dashboardState = signal<'loading' | 'loaded' | 'missing' | 'error'>('loading');
  readonly dashboardError = signal<string | null>(null);

  readonly selectedSection = signal<DashboardSection | null>(null);
  readonly activeSection = computed<DashboardSection>(() => {
    const selected = this.selectedSection();
    if (selected) return selected;
    if (this.dashboardState() === 'loaded') return 'overview';
    if (this.dashboardState() === 'loading') return 'screenshots';
    if (this.manifest() || this.state.error() || this.loading()) return 'screenshots';
    return 'overview';
  });
  readonly repository = computed(() => this.dashboardReport()?.repository?.trim() || null);
  readonly documentTitle = computed(() => {
    const section = SECTION_TITLES[this.activeSection()];
    const repository = this.repository();
    return repository
      ? `${section} · ${repository} — CI Report`
      : `${section} — CI Report Dashboard`;
  });
  readonly manifest = this.state.manifest;
  readonly summary = this.state.summary;
  readonly overview = this.state.overview;
  readonly loading = this.state.loading;
  readonly error = this.state.error;
  readonly filters = this.state.filters;
  readonly sortKey = this.state.sortKey;
  readonly reportView = this.state.reportView;
  readonly viewerEntry = this.state.viewerEntry;
  readonly viewerMode = this.state.viewerMode;
  readonly copyStatus = this.state.copyStatus;
  readonly copyFallbackUrl = this.state.copyFallbackUrl;
  readonly reducedMotion = this.state.reducedMotion;
  readonly themePreference = this.theme.preference;
  readonly resolvedReportTheme = this.theme.resolvedTheme;
  readonly matrixAvailable = computed(() => isMatrixSuitable(this.manifest()));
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

  constructor() {
    effect(() => {
      if (typeof document !== 'undefined') {
        document.title = this.documentTitle();
      }
    });
  }

  ngOnInit(): void {
    if (
      typeof window !== 'undefined' &&
      new URLSearchParams(window.location.search).has('shot')
    ) {
      this.selectedSection.set('screenshots');
    }
    void Promise.all([this.state.loadOptional(), this.loadDashboard()]);
  }

  private async loadDashboard(): Promise<void> {
    const result = await this.dashboardData.load();
    if (result.status === 'loaded') {
      this.dashboardReport.set(result.report);
      this.dashboardState.set('loaded');
      this.dashboardError.set(null);
    } else if (result.status === 'missing') {
      this.dashboardReport.set(null);
      this.dashboardState.set('missing');
      this.dashboardError.set(null);
    } else {
      this.dashboardReport.set(null);
      this.dashboardState.set('error');
      this.dashboardError.set(result.error);
    }
  }

  ngOnDestroy(): void {
    this.state.destroy();
  }

  selectSection(section: DashboardSection): void {
    this.selectedSection.set(section);
  }

  setThemePreference(preference: ReportThemePreference): void {
    this.theme.setPreference(preference);
  }

  updateFilter(field: Parameters<typeof this.state.updateFilter>[0], value: string): void {
    this.state.updateFilter(field, value);
  }

  updateSort(value: string): void {
    this.state.updateSort(value);
  }

  updateView(value: string): void {
    this.state.updateView(value);
  }

  resetFilters(): void {
    this.state.resetFilters();
  }

  setViewerMode(mode: ViewerMode): void {
    this.state.setViewerMode(mode);
  }

  copyFilteredViewLink(): Promise<void> {
    return this.state.copyFilteredViewLink();
  }

  copyScreenshotLink(): Promise<void> {
    return this.state.copyScreenshotLink();
  }
}
