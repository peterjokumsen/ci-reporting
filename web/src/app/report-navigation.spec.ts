import { describe, expect, it } from 'vitest';
import {
  indexHrefForPathname,
  mergeScreenshotSearchParams,
  parseSectionSearch,
  updateSectionSearch,
} from './report-navigation';

describe('report navigation URL helpers', () => {
  it('parses valid, absent and invalid section parameters', () => {
    expect(parseSectionSearch('')).toEqual({ section: null, invalid: null });
    expect(parseSectionSearch('?section=quality')).toEqual({ section: 'quality', invalid: null });
    expect(parseSectionSearch('?section=nx&view=matrix')).toEqual({
      section: 'nx',
      invalid: null,
    });
    expect(parseSectionSearch('?section=bogus&status=changed')).toEqual({
      section: null,
      invalid: 'bogus',
    });
  });

  it('updates only the section parameter and preserves screenshot state', () => {
    const updated = updateSectionSearch('?view=matrix&status=changed', 'quality');
    expect(new URLSearchParams(updated).get('section')).toBe('quality');
    expect(new URLSearchParams(updated).get('view')).toBe('matrix');
    expect(new URLSearchParams(updated).get('status')).toBe('changed');
    expect(updateSectionSearch(updated, null)).toBe('?view=matrix&status=changed');
  });

  it('merges screenshot state without dropping section or unrelated parameters', () => {
    const merged = mergeScreenshotSearchParams(
      '?section=screenshots&status=changed&keep=1',
      '?app=consumer-app&view=changes',
    );
    const params = new URLSearchParams(merged);
    expect(params.get('section')).toBe('screenshots');
    expect(params.get('keep')).toBe('1');
    expect(params.get('app')).toBe('consumer-app');
    expect(params.get('view')).toBe('changes');
    expect(params.getAll('status')).toEqual([]);
  });

  it('resolves report index links only for assembled nightly and PR layouts', () => {
    expect(indexHrefForPathname('/ci-reporting/nightly/')).toBe('/ci-reporting/');
    expect(indexHrefForPathname('/ci-reporting/nightly')).toBe('/ci-reporting/');
    expect(indexHrefForPathname('/ci-reporting/pr/42/')).toBe('/ci-reporting/');
    expect(indexHrefForPathname('/nightly/')).toBe('/');
    expect(indexHrefForPathname('/pr/7')).toBe('/');
    expect(indexHrefForPathname('/')).toBeNull();
    expect(indexHrefForPathname('/standalone/report/')).toBeNull();
  });
});
