import { describe, expect, it } from 'vitest';
import {
  formatCount,
  formatDuration,
  formatPercent,
  isFailureStatus,
  isNotApplicableStatus,
  safeHttpUrl,
  shortSha,
  statusClass,
  statusLabel,
} from './dashboard-format';

describe('dashboard formatting helpers', () => {
  it('formats durations, counts and percentages including unavailable values', () => {
    expect(formatDuration(null)).toBe('unavailable');
    expect(formatDuration(undefined)).toBe('unavailable');
    expect(formatDuration(Number.NaN)).toBe('unavailable');
    expect(formatDuration(-1)).toBe('unavailable');
    expect(formatDuration(0)).toBe('0s');
    expect(formatDuration(4)).toBe('4s');
    expect(formatDuration(1.5)).toBe('1.5s');
    expect(formatDuration(125)).toBe('2m 5s');

    expect(formatCount(null)).toBe('unavailable');
    expect(formatCount(-2)).toBe('unavailable');
    expect(formatCount(Number.POSITIVE_INFINITY)).toBe('unavailable');
    expect(formatCount(1234)).toBe('1,234');

    expect(formatPercent(null)).toBe('unavailable');
    expect(formatPercent(-1)).toBe('unavailable');
    expect(formatPercent(50)).toBe('50%');
    expect(formatPercent(12.5)).toBe('12.5%');
    expect(formatPercent(12.345)).toBe('12.35%');
    expect(formatPercent(0)).toBe('0%');
  });

  it('validates safe URLs, short SHAs and status labels', () => {
    expect(safeHttpUrl(null)).toBeNull();
    expect(safeHttpUrl('')).toBeNull();
    expect(safeHttpUrl('not a url')).toBeNull();
    expect(safeHttpUrl('javascript:alert(1)')).toBeNull();
    expect(safeHttpUrl('https://example.test/path')).toBe('https://example.test/path');
    expect(safeHttpUrl('http://example.test')).toBe('http://example.test');

    expect(shortSha(null)).toBe('unavailable');
    expect(shortSha('short')).toBe('short');
    expect(shortSha('0123456789abcdef')).toBe('0123456789ab');

    expect(statusLabel(null)).toBe('unknown');
    expect(statusLabel('  ')).toBe('unknown');
    expect(statusLabel(' success ')).toBe('success');
    expect(statusLabel('not-applicable')).toBe('N/A');
  });

  it('classifies statuses consistently', () => {
    for (const status of ['failure', 'failed', 'cancelled', 'blocked', 'unavailable', 'invalid', 'unknown']) {
      expect(isFailureStatus(status)).toBe(true);
    }
    expect(isFailureStatus('success')).toBe(false);
    for (const status of ['not-applicable', 'not-run', 'skipped', 'success', 'passed', 'compared']) {
      expect(isNotApplicableStatus(status)).toBe(true);
    }
    expect(isNotApplicableStatus('failure')).toBe(false);

    expect(statusClass(undefined)).toBe('is-warning');
    expect(statusClass('unknown')).toBe('is-warning');
    expect(statusClass('success')).toBe('is-success');
    expect(statusClass('compared')).toBe('is-success');
    expect(statusClass('failure')).toBe('is-failure');
    expect(statusClass('error')).toBe('is-failure');
    expect(statusClass('partial')).toBe('is-neutral');
  });
});
