import { describe, expect, it } from 'vitest';
import type { ScreenshotManifestEntry } from './manifest';
import {
  BLINK_INTERVAL_MS,
  defaultViewerMode,
  disabledModeReasons,
  imageKey,
  isViewerModeAvailable,
  modeUnavailableReason,
  overlayClipPath,
  viewerModeLabel,
  viewerTransform,
} from './report-viewer';
import { VIEWER_MODES } from './report-url';

const fullEntry: ScreenshotManifestEntry = {
  platform: 'web',
  app: 'consumer-app',
  device: 'desktop',
  state: 'ready',
  status: 'changed',
  images: {
    current: 'current.png',
    previous: 'previous.png',
    diff: 'diff.png',
  },
  diffPixels: 5,
  comparisonPixels: 100,
};

function entryWith(
  status: ScreenshotManifestEntry['status'],
  images: ScreenshotManifestEntry['images'],
): ScreenshotManifestEntry {
  return {
    ...fullEntry,
    status,
    images,
    diffPixels: status === 'changed' ? 5 : undefined,
    comparisonPixels: status === 'changed' ? 100 : undefined,
  };
}

describe('report viewer helpers', () => {
  it('builds stable image keys and availability checks for every mode', () => {
    expect(imageKey(fullEntry, 'current')).toBe('web/consumer-app/desktop/ready/current');
    expect(BLINK_INTERVAL_MS).toBeGreaterThan(0);
    expect(VIEWER_MODES).toHaveLength(6);
    for (const mode of VIEWER_MODES) {
      expect(isViewerModeAvailable(fullEntry, mode, false)).toBe(true);
    }
    expect(isViewerModeAvailable(fullEntry, 'blink', true)).toBe(false);

    const currentOnly = entryWith('new', { current: 'current.png' });
    expect(isViewerModeAvailable(currentOnly, 'side-by-side', false)).toBe(false);
    expect(isViewerModeAvailable(currentOnly, 'overlay', false)).toBe(false);
    expect(isViewerModeAvailable(currentOnly, 'diff', false)).toBe(false);
    expect(isViewerModeAvailable(currentOnly, 'blink', false)).toBe(false);
    expect(isViewerModeAvailable(currentOnly, 'baseline', false)).toBe(false);
    expect(isViewerModeAvailable(currentOnly, 'current', false)).toBe(true);

    const baselineOnly = entryWith('removed', { previous: 'previous.png' });
    expect(isViewerModeAvailable(baselineOnly, 'baseline', false)).toBe(true);
    expect(isViewerModeAvailable(baselineOnly, 'current', false)).toBe(false);

    const changedCurrentOnly = entryWith('changed', { current: 'current.png' });
    expect(isViewerModeAvailable(changedCurrentOnly, 'diff', false)).toBe(false);
  });

  it('explains unavailable modes and picks a sensible default viewer mode', () => {
    const currentOnly = entryWith('new', { current: 'current.png' });
    expect(modeUnavailableReason(fullEntry, 'diff', false)).toBeNull();
    expect(modeUnavailableReason(fullEntry, 'blink', true)).toContain('reduced motion');
    expect(modeUnavailableReason(currentOnly, 'diff', false)).toContain('Pixel-diff');
    expect(modeUnavailableReason(currentOnly, 'baseline', false)).toContain('Baseline image');
    expect(modeUnavailableReason(currentOnly, 'side-by-side', false)).toContain(
      'Both baseline and current',
    );
    expect(modeUnavailableReason(entryWith('new', {}), 'current', false)).toContain(
      'Current image',
    );
    expect(disabledModeReasons(currentOnly, VIEWER_MODES, false).length).toBe(5);

    expect(defaultViewerMode(fullEntry)).toBe('side-by-side');
    expect(defaultViewerMode(entryWith('changed', { diff: 'diff.png' }))).toBe('diff');
    expect(defaultViewerMode(currentOnly)).toBe('current');
    expect(defaultViewerMode(entryWith('removed', { previous: 'previous.png' }))).toBe('baseline');
    expect(defaultViewerMode(entryWith('new', {}))).toBe('diff');
  });

  it('labels modes and computes transforms and clamped overlay clips', () => {
    expect(VIEWER_MODES.map((mode) => viewerModeLabel(mode))).toEqual([
      'Side by side',
      'Overlay slider',
      'Pixel diff',
      'Blink',
      'Current only',
      'Baseline only',
    ]);
    expect(viewerTransform(1.5, { x: 4, y: -2 })).toBe('translate(4px, -2px) scale(1.5)');
    expect(overlayClipPath(-10)).toBe('inset(0 0 0 0%)');
    expect(overlayClipPath(50)).toBe('inset(0 0 0 50%)');
    expect(overlayClipPath(150)).toBe('inset(0 0 0 100%)');
  });
});
