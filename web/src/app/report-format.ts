export const SHORT_COMMIT_LENGTH = 12;

export interface FormattedReportTimestamp {
  iso: string;
  display: string;
}

const UTC_MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

export function shortCommitSha(value: string | null | undefined): string {
  const trimmed = value?.trim() ?? '';
  return trimmed.length > SHORT_COMMIT_LENGTH
    ? trimmed.slice(0, SHORT_COMMIT_LENGTH)
    : trimmed;
}

export function isTruncatedCommitSha(value: string | null | undefined): boolean {
  return (value?.trim().length ?? 0) > SHORT_COMMIT_LENGTH;
}

/**
 * Formats an ISO/RFC3339 timestamp as readable UTC text while preserving the
 * exact original value for `<time datetime>` and disclosure code.
 */
export function formatReportTimestamp(
  value: string | null | undefined,
): FormattedReportTimestamp | null {
  const iso = value?.trim() ?? '';
  if (!iso) return null;
  const parsed = new Date(iso);
  if (Number.isNaN(parsed.getTime())) return null;
  const day = parsed.getUTCDate();
  const month = UTC_MONTHS[parsed.getUTCMonth()];
  const year = parsed.getUTCFullYear();
  const hours = String(parsed.getUTCHours()).padStart(2, '0');
  const minutes = String(parsed.getUTCMinutes()).padStart(2, '0');
  return {
    iso,
    display: `${month} ${day}, ${year}, ${hours}:${minutes} UTC`,
  };
}
