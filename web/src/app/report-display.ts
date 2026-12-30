import type { ScreenshotManifestEntry } from './manifest';

export function statusIcon(status: string): string {
  switch (status) {
    case 'changed':
      return 'Δ';
    case 'new':
      return '+';
    case 'removed':
      return '−';
    case 'unchanged':
      return '=';
    case 'not-compared':
      return '◌';
    case 'expected-missing':
    case 'missing':
      return '?';
    case 'failed':
      return '!';
    case 'not-run':
      return '·';
    case 'not-applicable':
      return '—';
    case 'unsupported':
      return '×';
    case 'unknown':
      return '?';
    case 'not-present':
      return '○';
    default:
      return '•';
  }
}

export function formatInteger(value: number): string {
  return new Intl.NumberFormat('en-US').format(value);
}

export function groupKey(platform: string, app: string): string {
  return `${platform}/${app}`;
}

export function groupPanelId(platform: string, app: string): string {
  const slug = `${platform}-${app}`.replace(/[^a-z0-9-]+/gi, '-').toLowerCase();
  return `report-group-${slug}`;
}

export function imageCaption(entry: ScreenshotManifestEntry, kind: string): string {
  return `${entry.platform} / ${entry.app} / ${entry.device} / ${entry.state} — ${kind}`;
}

export function downloadName(entry: ScreenshotManifestEntry, kind: string): string {
  return `${entry.app}-${entry.device}-${entry.state}-${kind}.png`;
}

export function sameEntry(left: ScreenshotManifestEntry, right: ScreenshotManifestEntry): boolean {
  return (
    left.platform === right.platform &&
    left.app === right.app &&
    left.device === right.device &&
    left.state === right.state
  );
}

export type ScreenshotLayout = 'desktop' | 'mobile';

const MOBILE_DEVICE_PATTERN =
  /(?:^|[-_.])(?:mobile|phone|iphone|android|pixel|ipad|tablet)(?:[-_.]|$)/i;

export function screenshotLayout(
  entry: Pick<ScreenshotManifestEntry, 'platform' | 'device'>,
): ScreenshotLayout {
  if (entry.platform === 'mobile') return 'mobile';
  return MOBILE_DEVICE_PATTERN.test(entry.device) ? 'mobile' : 'desktop';
}
