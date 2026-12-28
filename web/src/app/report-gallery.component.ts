import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { ReportChangesSummaryComponent } from './report-changes-summary.component';
import { formatInteger, groupPanelId } from './report-display';
import type { ReportAppGroup } from './report-filters';
import {
  ReportScreenshotCardComponent,
  type CardOpenEvent,
} from './report-screenshot-card.component';
import type { ReportView } from './report-url';

export interface GroupToggleEvent {
  platform: string;
  app: string;
}

@Component({
  selector: 'ci-report-gallery',
  standalone: true,
  imports: [ReportChangesSummaryComponent, ReportScreenshotCardComponent],
  templateUrl: './report-gallery.component.html',
  styleUrl: './report-gallery.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ReportGalleryComponent {
  readonly groups = input.required<readonly ReportAppGroup[]>();
  readonly collapsedGroups = input.required<ReadonlySet<string>>();
  readonly reportView = input.required<ReportView>();
  readonly changeCount = input.required<number>();
  readonly unchangedCount = input.required<number>();
  readonly showUnchangedInChanges = input.required<boolean>();

  readonly toggleUnchanged = output<void>();
  readonly groupToggle = output<GroupToggleEvent>();
  readonly openEntry = output<CardOpenEvent>();

  readonly format = formatInteger;
  readonly changeBreakdown = computed(() => {
    const entries = this.groups().flatMap((group) => group.entries);
    return {
      changed: entries.filter((entry) => entry.status === 'changed').length,
      new: entries.filter((entry) => entry.status === 'new').length,
      removed: entries.filter((entry) => entry.status === 'removed').length,
    };
  });

  isCollapsed(platform: string, app: string): boolean {
    return this.collapsedGroups().has(`${platform}/${app}`);
  }

  panelId(platform: string, app: string): string {
    return groupPanelId(platform, app);
  }
}
