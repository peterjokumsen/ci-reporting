import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import { isTruncatedCommitSha, shortCommitSha } from './report-format';

@Component({
  selector: 'ci-report-commit',
  standalone: true,
  template: `
    @if (trimmed(); as full) {
      <span class="commit-ref">
        <code class="commit-short" [attr.title]="full">{{ short() }}</code>
        @if (truncated()) {
          <details class="commit-details">
            <summary [attr.aria-label]="'Show full commit SHA ' + full">Full SHA</summary>
            <code class="commit-full">{{ full }}</code>
          </details>
        }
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

    .commit-ref {
      display: inline-flex;
      flex-wrap: wrap;
      align-items: baseline;
      gap: 0.3rem;
      min-width: 0;
      max-width: 100%;
    }

    .commit-short,
    .commit-full {
      font-family: var(--report-font-mono);
      font-size: var(--report-font-size-xs);
      overflow-wrap: anywhere;
    }

    .commit-details {
      display: inline;
      min-width: 0;
    }

    .commit-details summary {
      display: inline;
      color: var(--report-primary);
      font-size: var(--report-font-size-xs);
      font-weight: 600;
      cursor: pointer;
    }

    .commit-full {
      display: block;
      margin-top: 0.2rem;
      padding: 0.15rem 0.3rem;
      border-radius: var(--report-radius-sm);
      background: var(--report-surface);
      user-select: all;
    }

    .unknown-value {
      color: var(--report-text-muted);
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ReportCommitComponent {
  readonly sha = input<string | null | undefined>(null);
  readonly emptyLabel = input('unavailable');

  readonly trimmed = computed(() => this.sha()?.trim() ?? '');
  readonly short = computed(() => shortCommitSha(this.trimmed()));
  readonly truncated = computed(() => isTruncatedCommitSha(this.trimmed()));
}
