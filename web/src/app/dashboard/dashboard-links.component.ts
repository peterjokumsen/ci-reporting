import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import { safeHttpUrl } from './dashboard-format';
import type { DashboardDashboardLink, DashboardLinkKind } from './dashboard-report';

interface DashboardLinkGroupDefinition {
  id: string;
  label: string;
  kinds: readonly DashboardLinkKind[];
}

const LINK_GROUPS: readonly DashboardLinkGroupDefinition[] = [
  { id: 'workflow', label: 'Workflow & checks', kinds: ['run', 'job', 'check'] },
  { id: 'reports', label: 'Reports & artifacts', kinds: ['report', 'artifact', 'pages'] },
  { id: 'analysis', label: 'Cloud & documentation', kinds: ['cloud', 'docs'] },
];

@Component({
  selector: 'ci-dashboard-links',
  standalone: true,
  template: `
    @if (groups().length > 0) {
      <section class="dashboard-link-section" aria-label="Grouped report links">
        @if (heading()) {
          <h3>{{ heading() }}</h3>
        }
        <div class="dashboard-link-groups">
          @for (group of groups(); track group.id) {
            <section class="dashboard-link-group" [attr.data-link-group]="group.id">
              <h4>{{ group.label }}</h4>
              <ul>
                @for (link of group.links; track link.kind + link.url + link.label) {
                  <li>
                    <a [href]="link.safeUrl" target="_blank" rel="noopener noreferrer">{{
                      link.label
                    }}</a>
                  </li>
                }
              </ul>
            </section>
          }
        </div>
      </section>
    }
  `,
  styles: `
    :host {
      display: block;
    }

    .dashboard-link-section h3 {
      margin: var(--report-space-4) 0 var(--report-space-2);
      font-size: var(--report-font-size-base);
    }

    .dashboard-link-groups {
      display: grid;
      grid-template-columns: repeat(auto-fit, minmax(min(14rem, 100%), 1fr));
      gap: var(--report-space-3);
    }

    .dashboard-link-group {
      min-width: 0;
      padding: var(--report-space-3);
      border: var(--report-border-width) solid var(--report-border);
      border-radius: var(--report-radius-sm);
      background: var(--report-surface-variant);
    }

    .dashboard-link-group h4 {
      margin: 0 0 var(--report-space-2);
      color: var(--report-text-muted);
      font-size: var(--report-font-size-xs);
      font-weight: 700;
      letter-spacing: 0.04em;
      text-transform: uppercase;
    }

    ul {
      margin: 0;
      padding-left: 1.1rem;
    }

    li {
      margin: 0.3rem 0;
      overflow-wrap: anywhere;
    }

    a {
      color: var(--report-primary);
      font-size: var(--report-font-size-sm);
      font-weight: 600;
    }
  `,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DashboardLinksComponent {
  readonly links = input.required<readonly DashboardDashboardLink[]>();
  readonly heading = input('');

  readonly groups = computed(() => {
    const safeLinks = this.links()
      .map((link) => ({ ...link, safeUrl: safeHttpUrl(link.url) }))
      .filter((link): link is DashboardDashboardLink & { safeUrl: string } => link.safeUrl !== null);
    return LINK_GROUPS.map((group) => ({
      ...group,
      links: safeLinks.filter((link) => group.kinds.includes(link.kind)),
    })).filter((group) => group.links.length > 0);
  });
}
