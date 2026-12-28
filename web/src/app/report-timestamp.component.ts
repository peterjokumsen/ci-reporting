import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import { formatReportTimestamp } from './report-format';

@Component({
  selector: 'ci-report-timestamp',
  standalone: true,
  template: `
    @if (formatted(); as timestamp) {
      <span class="timestamp-ref">
        <time [attr.datetime]="timestamp.iso" [attr.title]="timestamp.iso">
          {{ timestamp.display }}
        </time>
        <details class="timestamp-details">
          <summary>Exact UTC</summary>
          <code class="timestamp-exact">{{ timestamp.iso }}</code>
        </details>
      </span>
    } @else {
      <span class="unknown-value">{{ emptyLabel() }}</span>
    }
  `,
  styles: `
    :host {
      display: inline;
      min-width: 0;
    }

    .timestamp-ref {
      display: inline-flex;
      flex-wrap: wrap;
      align-items: baseline;
      gap: 0.3rem;
      min-width: 0;
      max-width: 100%;
    }

    time {
      font-variant-numeric: tabular-nums;
    }

    .timestamp-details {
      display: inline;
      min-width: 0;
    }

    .timestamp-details summary {
      display: inline;
      color: var(--report-primary);
      font-size: var(--report-font-size-xs);
      font-weight: 600;
      cursor: pointer;
    }

    .timestamp-exact {
      display: block;
      margin-top: 0.2rem;
      padding: 0.15rem 0.3rem;
      border-radius: var(--report-radius-sm);
      background: var(--report-surface);
      font-family: var(--report-font-mono);
      font-size: var(--report-font-size-xs);
      overflow-wrap: anywhere;
      user-select: all;
    }

    .unknown-value {
      color: var(--report-text-muted);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ReportTimestampComponent {
  readonly value = input<string | null | undefined>(null);
  readonly emptyLabel = input('unknown');

  readonly formatted = computed(() => formatReportTimestamp(this.value()));
}
