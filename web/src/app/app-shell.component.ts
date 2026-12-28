import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import {
  DASHBOARD_SECTIONS,
  sectionLabel,
  type DashboardSection,
} from './report-navigation';
import type { ReportThemePreference } from './report-theme';
import { ReportThemeSelectorComponent } from './report-theme-selector.component';

export { DASHBOARD_SECTIONS, type DashboardSection };

export const APP_FALLBACK_TITLE = 'CI Report Dashboard';

@Component({
  selector: 'ci-app-shell',
  standalone: true,
  imports: [ReportThemeSelectorComponent],
  templateUrl: './app-shell.component.html',
  styleUrl: './app-shell.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AppShellComponent {
  readonly activeSection = input.required<DashboardSection>();
  readonly dashboardAvailable = input(false);
  readonly screenshotsAvailable = input(false);
  readonly repository = input<string | null>(null);
  readonly indexHref = input<string | null>(null);
  readonly visibleSections = input<readonly DashboardSection[] | null>(null);
  readonly themePreference = input.required<ReportThemePreference>();

  readonly sectionChange = output<DashboardSection>();
  readonly themePreferenceChange = output<ReportThemePreference>();

  readonly sections = DASHBOARD_SECTIONS;
  readonly displayedSections = computed(() => {
    const visible = this.visibleSections();
    if (!visible) return DASHBOARD_SECTIONS;
    return DASHBOARD_SECTIONS.filter((section) => visible.includes(section.id));
  });
  readonly hasRepository = computed(() => Boolean(this.repository()?.trim()));
  readonly repositoryName = computed(() => this.repository()?.trim() || APP_FALLBACK_TITLE);

  sectionAvailable(section: DashboardSection): boolean {
    return section === 'screenshots' ? this.screenshotsAvailable() : this.dashboardAvailable();
  }

  label(section: DashboardSection): string {
    return sectionLabel(section);
  }

  selectSection(section: DashboardSection): void {
    this.sectionChange.emit(section);
  }
}
