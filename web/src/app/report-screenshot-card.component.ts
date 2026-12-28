import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import type { ScreenshotManifestEntry } from './manifest';
import { imageCaption, screenshotLayout, statusIcon } from './report-display';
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
  readonly open = output<CardOpenEvent>();

  readonly statusIcon = statusIcon;
  readonly imageCaption = imageCaption;
  readonly layout = computed(() => screenshotLayout(this.entry()));

  metricText(entry: ScreenshotManifestEntry): string {
    return metricLabel(entry);
  }
}
