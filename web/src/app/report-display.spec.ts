import { describe, expect, it } from 'vitest';
import type { ScreenshotManifestEntry } from './manifest';
import {
  downloadName,
  formatInteger,
  groupKey,
  groupPanelId,
  imageCaption,
  sameEntry,
  statusIcon,
} from './report-display';

const entry: ScreenshotManifestEntry = {
  platform: 'web',
  app: 'consumer-app',
  device: 'desktop',
  state: 'ready',
  status: 'unchanged',
  images: { current: 'images/current/consumer-app/desktop/ready.png' },
};

describe('report display helpers', () => {
  it('maps every screenshot and matrix status to a deterministic icon', () => {
    expect(statusIcon('changed')).toBe('Δ');
    expect(statusIcon('new')).toBe('+');
    expect(statusIcon('removed')).toBe('−');
    expect(statusIcon('unchanged')).toBe('=');
    expect(statusIcon('expected-missing')).toBe('?');
    expect(statusIcon('missing')).toBe('?');
    expect(statusIcon('failed')).toBe('!');
    expect(statusIcon('not-run')).toBe('·');
    expect(statusIcon('not-applicable')).toBe('—');
    expect(statusIcon('unsupported')).toBe('×');
    expect(statusIcon('unknown')).toBe('?');
    expect(statusIcon('not-present')).toBe('○');
    expect(statusIcon('something-else')).toBe('•');
  });

  it('formats counts, group identifiers, image labels and entry identity', () => {
    expect(formatInteger(1234)).toBe('1,234');
    expect(groupKey('web', 'app')).toBe('web/app');
    expect(groupPanelId('web', 'My App!')).toBe('report-group-web-my-app-');
    expect(imageCaption(entry, 'current')).toBe(
      'web / consumer-app / desktop / ready — current',
    );
    expect(downloadName(entry, 'current')).toBe('consumer-app-desktop-ready-current.png');
    expect(sameEntry(entry, { ...entry })).toBe(true);
    expect(sameEntry(entry, { ...entry, device: 'phone' })).toBe(false);
  });
});
