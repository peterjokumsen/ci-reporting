import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import { formatDuration, safeHttpUrl, statusClass, statusLabel } from './dashboard-format';
import type { DashboardCheck, DashboardGateResult, DashboardReport } from './dashboard-report';

@Component({
  selector: 'ci-dashboard-check-matrix',
  standalone: true,
  templateUrl: './dashboard-check-matrix.component.html',
  styleUrl: './dashboard-check-matrix.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DashboardCheckMatrixComponent {
  readonly report = input.required<DashboardReport>();

  readonly gateResults = computed(() => this.report().gate.results);
  readonly checks = computed(() => {
    const items = [...this.report().checks];
    return items.sort((left, right) => {
      const rank = (item: DashboardCheck): number => {
        if (item.status === 'success' || item.status === 'not-applicable') return 2;
        return item.required ? 0 : 1;
      };
      return rank(left) - rank(right) || left.label.localeCompare(right.label);
    });
  });

  readonly formatDuration = formatDuration;
  readonly statusLabel = statusLabel;
  readonly statusClass = statusClass;

  jobUrl(job: string): string | null {
    const normalized = job.trim().toLowerCase();
    if (!normalized) return null;
    const match = this.report().links.find((link) => {
      if (link.kind !== 'job') return false;
      const label = link.label.trim().toLowerCase();
      return (
        label === normalized ||
        label.split(/\s+/).includes(normalized) ||
        label.includes(normalized)
      );
    });
    return safeHttpUrl(match?.url);
  }

  requirementLabel(result: DashboardGateResult): string {
    return result.required ? 'required' : 'informational';
  }
}
