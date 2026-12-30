import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { DashboardCoverageMeterComponent } from './dashboard-coverage-meter.component';
import { DashboardLinksComponent } from './dashboard-links.component';
import {
  formatCount,
  formatPercent,
  safeHttpUrl,
  statusClass,
  statusLabel,
} from './dashboard-format';
import { areVisualCountsComparable } from './dashboard-metrics';
import { ReportCommitComponent } from '../report-commit.component';
import { ReportTimestampComponent } from '../report-timestamp.component';
import type { DashboardReport } from './dashboard-report';

@Component({
  selector: 'ci-dashboard-quality',
  standalone: true,
  imports: [
    DashboardCoverageMeterComponent,
    DashboardLinksComponent,
    ReportCommitComponent,
    ReportTimestampComponent,
  ],
  templateUrl: './dashboard-quality.component.html',
  styleUrl: './dashboard-quality.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DashboardQualityComponent {
  readonly report = input.required<DashboardReport>();
  readonly openScreenshots = output<void>();

  readonly costs = computed(() => this.report().coverage);
  readonly sonarUrl = computed(() => safeHttpUrl(this.report().sonar.dashboardUrl));
  readonly qualityLinks = computed(() =>
    this.report()
      .links.filter((link) => ['report', 'artifact', 'pages', 'check', 'docs'].includes(link.kind))
      .map((link) => ({ ...link, safeUrl: safeHttpUrl(link.url) }))
      .filter((link): link is typeof link & { safeUrl: string } => link.safeUrl !== null),
  );

  readonly formatCount = formatCount;
  readonly formatPercent = formatPercent;
  readonly safeUrl = safeHttpUrl;
  readonly statusClass = statusClass;
  readonly statusLabel = statusLabel;

  visualCountsComparable(): boolean {
    return areVisualCountsComparable(this.report());
  }

  retentionLabel(status: string): string {
    switch (status) {
      case 'applied':
        return 'Retained visual evidence applied';
      case 'none':
        return 'No retained visual evidence';
      case 'unavailable':
        return 'Retained visual evidence unavailable';
      default:
        return status || 'unknown';
    }
  }

  captureLabel(status: string): string {
    switch (status) {
      case 'not-affected':
        return 'Not affected';
      case 'not-run':
        return 'Not run';
      default:
        return statusLabel(status);
    }
  }
}
