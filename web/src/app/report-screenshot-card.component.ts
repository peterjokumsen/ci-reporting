import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import type { ScreenshotManifestEntry, ScreenshotProjectVisual } from './manifest';
import { imageCaption, screenshotLayout, statusIcon } from './report-display';
import { shortCommitSha } from './report-format';
import { metricLabel } from './report-metrics';
import type { ViewerMode } from './report-url';

export interface CardOpenEvent {
  entry: ScreenshotManifestEntry;
  mode?: ViewerMode;
}

@Component({
  selector: 'ci-report-screenshot-card',
  standalone: true,
  host: {
    '[attr.data-status]': 'entry().status',
    '[attr.data-layout]': 'layout()',
  },
  templateUrl: './report-screenshot-card.component.html',
  styleUrl: './report-screenshot-card.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ReportScreenshotCardComponent {
  readonly entry = input.required<ScreenshotManifestEntry>();
  readonly project = input<ScreenshotProjectVisual | null>(null);
  readonly open = output<CardOpenEvent>();

  readonly statusIcon = statusIcon;
  readonly imageCaption = imageCaption;
  readonly layout = computed(() => screenshotLayout(this.entry()));
  readonly evidenceRun = computed(() => {
    const project = this.project();
    const run = project?.evidence?.run ?? project?.capture.run ?? null;
    if (!run) return null;
    const parts: string[] = [];
    if (run.runId !== undefined && run.runId !== null) parts.push(`run #${run.runId}`);
    if (run.attempt) parts.push(`attempt ${run.attempt}`);
    if (run.commit) parts.push(`commit ${shortCommitSha(run.commit)}`);
    return parts.length > 0 ? parts.join(' · ') : null;
  });
  readonly retainedEvidence = computed(() => this.project()?.evidence?.retained === true);

  metricText(entry: ScreenshotManifestEntry): string {
    return metricLabel(entry);
  }
}
