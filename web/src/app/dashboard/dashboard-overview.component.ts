import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { DashboardCheckMatrixComponent } from './dashboard-check-matrix.component';
import { DashboardLinksComponent } from './dashboard-links.component';
import { DashboardSummaryComponent } from './dashboard-summary.component';
import { isAffectedApplicable } from './dashboard-capabilities';
import { ReportCommitComponent } from '../report-commit.component';
import { ReportTimestampComponent } from '../report-timestamp.component';
import {
  formatDuration,
  isFailureStatus,
  safeHttpUrl,
  statusClass,
  statusLabel,
} from './dashboard-format';
import type { DashboardCheck, DashboardReport } from './dashboard-report';

@Component({
  selector: 'ci-dashboard-overview',
  standalone: true,
  imports: [
    DashboardCheckMatrixComponent,
    DashboardLinksComponent,
    DashboardSummaryComponent,
    ReportCommitComponent,
    ReportTimestampComponent,
  ],
  templateUrl: './dashboard-overview.component.html',
  styleUrl: './dashboard-overview.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DashboardOverviewComponent {
  readonly report = input.required<DashboardReport>();
  readonly screenshotsAvailable = input(false);

  readonly openQuality = output<void>();
  readonly openScreenshots = output<void>();

  readonly affectedApplicable = computed(() => isAffectedApplicable(this.report()));

  readonly failedChecks = computed<DashboardCheck[]>(() =>
    this.report().checks.filter((check) => check.required && isFailureStatus(check.status)),
  );
  readonly errorDiagnostics = computed(() =>
    this.report().diagnostics.filter((item) => item.severity === 'error'),
  );
  readonly warningDiagnostics = computed(() =>
    this.report().diagnostics.filter((item) => item.severity === 'warning'),
  );
  readonly overallFailed = computed(() => {
    const report = this.report();
    return (
      report.gate.status === 'failure' ||
      report.status === 'failure' ||
      report.gate.status === 'cancelled' ||
      report.status === 'cancelled'
    );
  });
  readonly formatDuration = formatDuration;
  readonly safeUrl = safeHttpUrl;
  readonly statusLabel = statusLabel;
  readonly statusClass = statusClass;

  prUrl(): string | null {
    const report = this.report();
    if (!report.candidate.pullRequest) return null;
    if (!/^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/.test(report.repository)) return null;
    return `https://github.com/${report.repository}/pull/${report.candidate.pullRequest}`;
  }

  affectedStatusLabel(): string {
    return this.report().noAffected === null ? 'Affected-task status' : 'Affected tasks';
  }

  noAffectedLabel(): string {
    if (!this.affectedApplicable()) {
      return 'N/A — affected-project scope is explicitly not applicable';
    }
    const value = this.report().noAffected;
    if (value === true) return 'None — verified no affected tasks';
    if (value === false) return 'Present — affected tasks were recorded';
    return 'Unknown — task metadata unavailable or incomplete';
  }

  elapsedLabel(): string {
    const elapsed = this.report().run.elapsedSeconds ?? this.report().timings.elapsedSeconds;
    if (elapsed !== null) return `${formatDuration(elapsed)} (measured through report generation)`;
    if (this.report().timings.reason) return `unavailable — ${this.report().timings.reason}`;
    return 'unavailable';
  }

  scopeSummary(): string {
    const scope = this.report().scope;
    if (scope.mode === 'full') {
      return `Full-scope validation fallback (${scope.reason || 'reason unavailable'}) · validation ${scope.validationMode} (${scope.validationReason || 'reason unavailable'})`;
    }
    return `${scope.mode} (${scope.reason}) · validation ${scope.validationMode} (${scope.validationReason})`;
  }

  stackContext(): string {
    const baseRef = this.report().candidate.baseRef;
    if (!baseRef) return 'Base ref unavailable';
    if (baseRef === 'main') return 'Targets main';
    return `Stacked / non-main target: ${baseRef}`;
  }
}
