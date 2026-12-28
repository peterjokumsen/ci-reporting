import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import { formatPercent } from './dashboard-format';

@Component({
  selector: 'ci-dashboard-coverage-meter',
  standalone: true,
  template: `
    <div class="coverage-meter" [attr.data-available]="hasPercent()">
      <div class="coverage-meter__head">
        <span class="coverage-meter__label">{{ label() }}</span>
        <span class="coverage-meter__value">{{ percentLabel() }}</span>
      </div>
      @if (hasPercent()) {
        <div
          class="coverage-meter__track"
          role="progressbar"
          [attr.aria-label]="label()"
          aria-valuemin="0"
          aria-valuemax="100"
          [attr.aria-valuenow]="clampedPercent()"
          [attr.aria-valuetext]="percentLabel() + ' — ' + detail()"
        >
          <span
            class="coverage-meter__fill"
            [style.width.%]="clampedPercent()"
            aria-hidden="true"
          ></span>
        </div>
      }
      <p class="coverage-meter__detail">{{ detail() }}</p>
    </div>
  `,
  styles: `
    :host {
      display: block;
      min-width: 0;
    }

    .coverage-meter {
      display: grid;
      gap: 0.3rem;
      min-width: 0;
    }

    .coverage-meter__head {
      display: flex;
      flex-wrap: wrap;
      align-items: baseline;
      justify-content: space-between;
      gap: var(--report-space-2);
    }

    .coverage-meter__label {
      font-size: var(--report-font-size-xs);
      font-weight: 700;
      letter-spacing: 0.04em;
      text-transform: uppercase;
      color: var(--report-text-muted);
    }

    .coverage-meter__value {
      font-size: var(--report-font-size-sm);
      font-weight: 700;
      font-variant-numeric: tabular-nums;
    }

    .coverage-meter__track {
      width: 100%;
      height: 0.6rem;
      overflow: hidden;
      border: var(--report-border-width) solid var(--report-border);
      border-radius: var(--report-radius-pill);
      background: var(--report-surface-inset);
    }

    .coverage-meter__fill {
      display: block;
      height: 100%;
      border-radius: inherit;
      background: var(--report-primary);
    }

    .coverage-meter__detail {
      margin: 0;
      color: var(--report-text-muted);
      font-size: var(--report-font-size-xs);
      overflow-wrap: anywhere;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DashboardCoverageMeterComponent {
  readonly label = input.required<string>();
  readonly percent = input<number | null>(null);
  readonly detail = input('');

  readonly hasPercent = computed(
    () => typeof this.percent() === 'number' && Number.isFinite(this.percent()),
  );
  readonly percentLabel = computed(() =>
    this.hasPercent() ? formatPercent(this.percent()) : 'Unavailable',
  );
  readonly clampedPercent = computed(() =>
    Math.min(100, Math.max(0, this.percent() ?? 0)),
  );
}
