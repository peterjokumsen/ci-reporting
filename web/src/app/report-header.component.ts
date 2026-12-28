import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import type { ScreenshotManifestSummary, ScreenshotStatus } from './manifest';
import { formatInteger } from './report-display';

@Component({
  selector: 'ci-report-header',
  standalone: true,
  templateUrl: './report-header.component.html',
  styleUrl: './report-header.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ReportHeaderComponent {
  readonly baselineLabel = input<string | null>(null);
  readonly summary = input<ScreenshotManifestSummary | null>(null);
  readonly selectedStatuses = input.required<readonly ScreenshotStatus[]>();

  readonly statusToggle = output<ScreenshotStatus>();
  readonly totalSelect = output<void>();

  readonly format = formatInteger;

  isStatusSelected(status: ScreenshotStatus): boolean {
    return this.selectedStatuses().includes(status);
  }

  isTotalSelected(): boolean {
    return this.selectedStatuses().length === 0;
  }
}
