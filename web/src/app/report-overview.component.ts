import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import type { ScreenshotManifest } from './manifest';
import { ReportCommitComponent } from './report-commit.component';
import { displayRunValue, resolveReportOverview, safeRunUrl } from './report-provenance';
import { ReportTimestampComponent } from './report-timestamp.component';

@Component({
  selector: 'ci-report-overview',
  standalone: true,
  imports: [ReportCommitComponent, ReportTimestampComponent],
  templateUrl: './report-overview.component.html',
  styleUrl: './report-overview.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ReportOverviewComponent {
  readonly manifest = input<ScreenshotManifest | null>(null);

  readonly overview = computed(() => {
    const current = this.manifest();
    return current ? resolveReportOverview(current) : null;
  });

  readonly displayRunValue = displayRunValue;
  readonly safeRunUrl = safeRunUrl;
}
