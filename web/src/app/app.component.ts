import { ChangeDetectionStrategy, Component, OnInit, inject, signal } from '@angular/core';
import { AppShellComponent, type DashboardSection } from './app-shell.component';
import type { ScreenshotManifest } from './manifest';
import { ReportDataService } from './report-data.service';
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

  ngOnInit(): void {
    void this.loadManifest();
  }

  selectSection(section: DashboardSection): void {
    this.activeSection.set(section);
  }

  setThemePreference(preference: ReportThemePreference): void {
    this.theme.setPreference(preference);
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
