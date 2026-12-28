import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { AppShellComponent, type DashboardSection } from './app-shell.component';
import type { ReportThemePreference } from './report-theme';
import { ReportThemeService } from './report-theme.service';

@Component({
  selector: 'ci-ci-dashboard-root',
  standalone: true,
  imports: [AppShellComponent],
  providers: [ReportThemeService],
  templateUrl: './app.component.html',
  styleUrl: './app.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AppComponent {
  readonly theme = inject(ReportThemeService);
  readonly themePreference = this.theme.preference;
  readonly activeSection = signal<DashboardSection>('overview');

  selectSection(section: DashboardSection): void {
    this.activeSection.set(section);
  }

  setThemePreference(preference: ReportThemePreference): void {
    this.theme.setPreference(preference);
  }
}
