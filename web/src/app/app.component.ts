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
import { AppShellComponent } from './app-shell.component';
import { ComparisonViewerComponent } from './comparison-viewer.component';
import { DashboardAffectedComponent } from './dashboard/dashboard-affected.component';
import {
  isAffectedApplicable,
  isNxApplicable,
} from './dashboard/dashboard-capabilities';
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
import {
  DASHBOARD_SECTIONS,
  indexHrefForPathname,
  parseSectionSearch,
  sectionLabel,
  updateSectionSearch,
  type DashboardSection,
  type ParsedSection,
} from './report-navigation';
import { ReportStateService } from './report-state.service';
import type { ReportThemePreference } from './report-theme';
import { ReportThemeService } from './report-theme.service';
import type { ViewerMode } from './report-url';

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
  readonly indexHref = signal<string | null>(null);
  readonly navigationNotices = signal<readonly string[]>([]);
  readonly activeSection = computed<DashboardSection>(() => {
    const selected = this.selectedSection();
    if (selected) return selected;
    if (this.dashboardState() === 'loaded') return 'overview';
    if (this.dashboardState() === 'loading') return 'screenshots';
    if (this.manifest() || this.state.error() || this.loading()) return 'screenshots';
    return 'overview';
  });
  readonly visibleSections = computed<readonly DashboardSection[]>(() => {
    const report = this.dashboardReport();
    return DASHBOARD_SECTIONS.map((section) => section.id).filter((section) => {
      if (!report || this.dashboardState() !== 'loaded') return true;
      if (section === 'nx') return isNxApplicable(report);
      if (section === 'affected') return isAffectedApplicable(report);
      return true;
    });
  });
  readonly repository = computed(() => this.dashboardReport()?.repository?.trim() || null);
  readonly documentTitle = computed(() => {
    const section = sectionLabel(this.activeSection());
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

  private destroyed = false;

  private readonly handleSectionPopState = (): void => {
    if (typeof window === 'undefined') return;
    this.restoreSectionFromLocation(parseSectionSearch(window.location.search));
  };

  constructor() {
    effect(() => {
      if (typeof document !== 'undefined') {
        document.title = this.documentTitle();
      }
    });
    if (typeof window !== 'undefined') {
      window.addEventListener('popstate', this.handleSectionPopState);
    }
  }

  ngOnInit(): void {
    if (typeof window !== 'undefined') {
      this.indexHref.set(indexHrefForPathname(window.location.pathname));
    }
    let requested: ParsedSection =
      typeof window !== 'undefined'
        ? parseSectionSearch(window.location.search)
        : { section: null, invalid: null };
    if (
      typeof window !== 'undefined' &&
      requested.section === null &&
      requested.invalid === null &&
      new URLSearchParams(window.location.search).has('shot')
    ) {
      requested = { section: 'screenshots', invalid: null };
    }
    if (requested.section !== null) {
      this.selectedSection.set(requested.section);
    }
    void Promise.all([this.state.loadOptional(), this.loadDashboard()]).then(() => {
      if (!this.destroyed) {
        this.restoreSectionFromLocation(requested);
      }
    });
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
    this.destroyed = true;
    if (typeof window !== 'undefined') {
      window.removeEventListener('popstate', this.handleSectionPopState);
    }
    this.state.destroy();
  }

  selectSection(section: DashboardSection): void {
    this.selectedSection.set(section);
    this.navigationNotices.set([]);
    this.setSectionUrl(section, 'push');
  }

  sectionAvailable(section: DashboardSection): boolean {
    if (section === 'screenshots') return Boolean(this.manifest());
    if (this.dashboardState() !== 'loaded') return false;
    const report = this.dashboardReport();
    if (!report) return false;
    if (section === 'nx') return isNxApplicable(report);
    if (section === 'affected') return isAffectedApplicable(report);
    return true;
  }

  sectionApplicable(section: DashboardSection): boolean {
    const report = this.dashboardReport();
    if (!report) return true;
    if (section === 'nx') return isNxApplicable(report);
    if (section === 'affected') return isAffectedApplicable(report);
    return true;
  }

  private sectionAvailabilityReason(section: DashboardSection): string {
    const report = this.dashboardReport();
    if (report && this.dashboardState() === 'loaded') {
      if (section === 'nx' && !isNxApplicable(report)) {
        return 'is not applicable to this report';
      }
      if (section === 'affected' && !isAffectedApplicable(report)) {
        return 'is not applicable to this report';
      }
    }
    return 'is unavailable in this report';
  }

  private fallbackSection(): DashboardSection {
    if (this.dashboardState() === 'loaded') return 'overview';
    if (this.manifest()) return 'screenshots';
    if (this.dashboardState() === 'error') return 'overview';
    if (this.state.error()) return 'screenshots';
    return 'overview';
  }

  private restoreSectionFromLocation(requested: ParsedSection): void {
    const notices: string[] = [];
    let target = requested.section;
    if (requested.invalid !== null) {
      const fallback = this.fallbackSection();
      notices.push(
        `Unknown section "${requested.invalid}" was ignored; showing ${sectionLabel(fallback)}.`,
      );
      target = fallback;
    } else if (target !== null && !this.sectionAvailable(target)) {
      const fallback = this.fallbackSection();
      if (fallback !== target) {
        notices.push(
          `${sectionLabel(target)} ${this.sectionAvailabilityReason(target)}; showing ${sectionLabel(fallback)}.`,
        );
        target = fallback;
      }
    }
    const shouldRewrite =
      requested.invalid !== null ||
      (requested.section !== null && target !== requested.section);
    this.selectedSection.set(target);
    this.navigationNotices.set(notices);
    if (shouldRewrite && target !== null) {
      this.setSectionUrl(target, 'replace');
    }
  }

  private setSectionUrl(section: DashboardSection | null, mode: 'push' | 'replace'): void {
    if (typeof window === 'undefined' || typeof window.history?.pushState !== 'function') return;
    const search = updateSectionSearch(window.location.search, section);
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
  }

  setThemePreference(preference: ReportThemePreference): void {
    this.theme.setPreference(preference);
  }

  openScreenshotChanges(): void {
    this.selectSection('screenshots');
    this.state.updateView('changes', 'replace');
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

  projectFor(app: string | undefined) {
    if (!app) return null;
    return this.manifest()?.projects?.find((project) => project.app === app) ?? null;
  }
}
