import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { DashboardCoverageMeterComponent } from './dashboard-coverage-meter.component';
import { statusClass, statusLabel } from './dashboard-format';
import { buildDashboardSummary } from './dashboard-metrics';
import type { DashboardReport } from './dashboard-report';

@Component({
  selector: 'ci-dashboard-summary',
  standalone: true,
  imports: [DashboardCoverageMeterComponent],
  templateUrl: './dashboard-summary.component.html',
  styleUrl: './dashboard-summary.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DashboardSummaryComponent {
  readonly report = input.required<DashboardReport>();
  readonly screenshotsAvailable = input(false);

  readonly openQuality = output<void>();
  readonly openScreenshots = output<void>();

  readonly summary = computed(() => buildDashboardSummary(this.report()));

  readonly statusClass = statusClass;
  readonly statusLabel = statusLabel;
}
