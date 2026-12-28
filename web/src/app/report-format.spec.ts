import { describe, expect, it } from 'vitest';
import {
  formatReportTimestamp,
  isTruncatedCommitSha,
  shortCommitSha,
} from './report-format';

describe('report metadata formatting', () => {
  it('shortens long commit hashes while preserving shorter identifiers', () => {
    expect(shortCommitSha('f9e8d7c6b5a4938271605f4e3d2c1b0a99887766')).toBe('f9e8d7c6b5a4');
    expect(shortCommitSha('head456')).toBe('head456');
    expect(shortCommitSha('  abcdef1234567890  ')).toBe('abcdef123456');
    expect(shortCommitSha(null)).toBe('');
    expect(isTruncatedCommitSha('f9e8d7c6b5a4938271605f4e3d2c1b0a99887766')).toBe(true);
    expect(isTruncatedCommitSha('head456')).toBe(false);
  });

  it('formats readable UTC timestamps and preserves the exact original value', () => {
    expect(formatReportTimestamp('2026-12-25T10:00:00Z')).toEqual({
      iso: '2026-12-25T10:00:00Z',
      display: 'Dec 25, 2026, 10:00 UTC',
    });
    expect(formatReportTimestamp('2026-12-25T12:30:00+02:00')).toEqual({
      iso: '2026-12-25T12:30:00+02:00',
      display: 'Dec 25, 2026, 10:30 UTC',
    });
    expect(formatReportTimestamp(null)).toBeNull();
    expect(formatReportTimestamp('')).toBeNull();
    expect(formatReportTimestamp('not-a-date')).toBeNull();
  });
});
