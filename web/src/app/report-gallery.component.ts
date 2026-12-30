import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { ReportChangesSummaryComponent } from './report-changes-summary.component';
import { formatInteger, groupPanelId } from './report-display';
import type { ReportAppGroup } from './report-filters';
import type { ScreenshotProjectVisual } from './manifest';
import { captureStatusLabel } from './report-provenance';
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
  readonly notComparedCount = input(0);
  readonly showUnchangedInChanges = input.required<boolean>();
  readonly projects = input<readonly ScreenshotProjectVisual[]>([]);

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

  projectFor(app: string): ScreenshotProjectVisual | null {
    return this.projects().find((project) => project.app === app) ?? null;
  }

  captureLabel(project: ScreenshotProjectVisual | null): string | null {
    if (!project) return null;
    return captureStatusLabel(project.capture.status);
  }

  isRetained(project: ScreenshotProjectVisual | null): boolean {
    return project?.evidence?.retained === true;
  }
}
