import { ChangeDetectionStrategy, Component, input } from '@angular/core';

@Component({
  selector: 'ci-mutable-link-notice',
  standalone: true,
  template: `
    <p class="url-mutability-note" role="note">
      <strong>Latest report link — mutable:</strong> copies point to the latest published report at
      this URL, not an immutable historical snapshot.
      @if (runContextLabel()) {
        <span class="url-mutability-context">Current run context: {{ runContextLabel() }}.</span>
      }
    </p>
  `,
  styles: `
    :host {
      display: block;
      min-width: 0;
    }

    .url-mutability-note {
      margin: var(--report-space-2) 0 0;
      color: var(--report-text-muted);
      font-size: var(--report-font-size-sm);
      overflow-wrap: anywhere;
    }

    .url-mutability-context {
      display: block;
      margin-top: 0.15rem;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MutableLinkNoticeComponent {
  readonly runContextLabel = input('');
}
