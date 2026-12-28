import {
  resolveExpectedCoverage,
  scenarioKey,
  type ExpectedCoverageOutcome,
  type ExpectedCoverageResult,
} from './expected-coverage';
import type {
  ExpectedScenarioTheme,
  ScreenshotManifest,
  ScreenshotManifestEntry,
  ScreenshotPlatform,
  ScreenshotStatus,
} from './manifest';
import { entryTheme, filterEntries, matchesSearch, type ReportFilters } from './report-filters';

export type MatrixOutcome =
  ScreenshotStatus | Exclude<ExpectedCoverageOutcome, 'captured'> | 'not-present';

export interface MatrixCell {
  key: string;
  device: string;
  state: string;
  outcome: MatrixOutcome;
  label: string;
  cssClass: string;
  entry: ScreenshotManifestEntry | null;
}

export interface MatrixRow {
  state: string;
  theme: string;
  cells: MatrixCell[];
}

export interface MatrixGroup {
  platform: ScreenshotPlatform;
  app: string;
  devices: string[];
  rows: MatrixRow[];
}

interface GroupSource {
  platform: ScreenshotPlatform;
  app: string;
  expected: ScreenshotManifest['expected'];
  entries: ScreenshotManifestEntry[];
}

export function isMatrixSuitable(manifest: ScreenshotManifest | null): boolean {
  return Boolean(manifest?.expected && manifest.expected.length > 0);
}

export function matrixOutcomeDisplay(outcome: MatrixOutcome): {
  label: string;
  cssClass: string;
} {
  switch (outcome) {
    case 'changed':
      return { label: 'Changed', cssClass: 'status-changed' };
    case 'new':
      return { label: 'New', cssClass: 'status-new' };
    case 'removed':
      return { label: 'Removed', cssClass: 'status-removed' };
    case 'unchanged':
      return { label: 'Unchanged', cssClass: 'status-unchanged' };
    case 'expected-missing':
      return { label: 'Missing', cssClass: 'matrix-status-missing' };
    case 'failed':
      return { label: 'Failed capture', cssClass: 'matrix-status-failed' };
    case 'not-run':
      return { label: 'Not run', cssClass: 'matrix-status-not-run' };
    case 'not-applicable':
      return { label: 'Not applicable', cssClass: 'matrix-status-not-applicable' };
    case 'unsupported':
      return { label: 'Unsupported', cssClass: 'matrix-status-unsupported' };
    case 'unknown':
      return { label: 'Unknown', cssClass: 'matrix-status-unknown' };
    case 'not-present':
      return { label: 'Not present', cssClass: 'matrix-status-not-present' };
  }
}

/**
 * Builds a platform/application comparison matrix using actual entries plus
 * optional expected coverage metadata. It never manufactures screenshot entries
 * and labels absent cells with the most specific available evidence.
 */
export function buildMatrixGroups(
  manifest: ScreenshotManifest,
  filters: ReportFilters,
): MatrixGroup[] {
  const entries = manifest.entries;
  const expected = manifest.expected ?? [];
  const coverage = new Map<string, ExpectedCoverageResult>();
  for (const result of resolveExpectedCoverage(manifest)) {
    const key = scenarioKey(result.scenario);
    if (!coverage.has(key)) coverage.set(key, result);
  }
  const actualByKey = new Map(entries.map((entry) => [scenarioKey(entry), entry]));
  const groups: GroupSource[] = [];
  const seenGroups = new Set<string>();
  for (const item of [...expected, ...entries]) {
    if (!matchesGroupFilters(item, filters)) continue;
    const groupKey = `${item.platform}/${item.app}`;
    if (seenGroups.has(groupKey)) continue;
    seenGroups.add(groupKey);
    groups.push({
      platform: item.platform,
      app: item.app,
      expected: expected.filter(
        (scenario) => scenario.platform === item.platform && scenario.app === item.app,
      ),
      entries: entries.filter(
        (entry) => entry.platform === item.platform && entry.app === item.app,
      ),
    });
  }
  groups.sort(
    (left, right) =>
      left.platform.localeCompare(right.platform) || left.app.localeCompare(right.app),
  );
  return groups
    .map((group) => buildMatrixGroup(group, filters, coverage, actualByKey))
    .filter((group): group is MatrixGroup => group !== null);
}

function matchesGroupFilters(
  item: { platform: ScreenshotPlatform; app: string; device: string; state: string },
  filters: ReportFilters,
): boolean {
  return (
    matchesSearch(item, filters.search) &&
    (filters.platforms.length === 0 || filters.platforms.includes(item.platform)) &&
    (filters.apps.length === 0 || filters.apps.includes(item.app))
  );
}

function buildMatrixGroup(
  group: GroupSource,
  filters: ReportFilters,
  coverage: Map<string, ExpectedCoverageResult>,
  actualByKey: Map<string, ScreenshotManifestEntry>,
): MatrixGroup | null {
  const filteredEntries = filterEntries(group.entries, filters, group.expected);
  const filteredByKey = new Map(filteredEntries.map((entry) => [scenarioKey(entry), entry]));
  const withoutStatus: ReportFilters = { ...filters, statuses: [] };
  const missingExpected = (group.expected ?? []).filter((scenario) => {
    const key = scenarioKey(scenario);
    return !actualByKey.has(key) && scenarioMatchesFilters(scenario, withoutStatus);
  });
  if (filteredEntries.length === 0 && missingExpected.length === 0) return null;

  const devices = orderedValues(
    (group.expected ?? []).map((scenario) => scenario.device),
    [
      ...filteredEntries.map((entry) => entry.device),
      ...missingExpected.map((scenario) => scenario.device),
    ],
  );
  const states = orderedValues(
    (group.expected ?? []).map((scenario) => scenario.state),
    [
      ...filteredEntries.map((entry) => entry.state),
      ...missingExpected.map((scenario) => scenario.state),
    ],
  );
  if (devices.length === 0 || states.length === 0) return null;
  const rows = states.map((state) => ({
    state,
    theme: resolveRowTheme(group.expected ?? [], filteredEntries, state),
    cells: devices.map((device) => {
      const key = `${group.platform}/${group.app}/${device}/${state}`;
      const entry = filteredByKey.get(key) ?? null;
      if (entry) {
        return matrixCell(group.platform, group.app, device, state, entry.status, entry);
      }
      const expectedResult = coverage.get(key);
      if (
        !actualByKey.has(key) &&
        expectedResult &&
        expectedResult.outcome !== 'captured'
      ) {
        return matrixCell(
          group.platform,
          group.app,
          device,
          state,
          expectedResult.outcome as MatrixOutcome,
          null,
        );
      }
      return matrixCell(group.platform, group.app, device, state, 'not-present', null);
    }),
  }));
  return { platform: group.platform, app: group.app, devices, rows };
}

function scenarioMatchesFilters(
  scenario: {
    platform: ScreenshotPlatform;
    app: string;
    device: string;
    state: string;
    theme?: ExpectedScenarioTheme;
  },
  filters: ReportFilters,
): boolean {
  if (!matchesSearch(scenario, filters.search)) return false;
  if (filters.platforms.length > 0 && !filters.platforms.includes(scenario.platform)) {
    return false;
  }
  if (filters.apps.length > 0 && !filters.apps.includes(scenario.app)) return false;
  if (filters.devices.length > 0 && !filters.devices.includes(scenario.device)) return false;
  if (filters.states.length > 0 && !filters.states.includes(scenario.state)) return false;
  if (filters.themes.length > 0) {
    const theme = themeForScenario(scenario.theme, scenario.state);
    const matchesTheme =
      theme === 'both' ||
      theme === 'any' ||
      (filters.themes as readonly string[]).includes(theme);
    if (!matchesTheme) return false;
  }
  return true;
}

function orderedValues(preferred: string[], available: string[]): string[] {
  const allowed = new Set(available);
  const result: string[] = [];
  for (const value of preferred) {
    if (allowed.has(value) && !result.includes(value)) result.push(value);
  }
  for (const value of uniqueSorted(available)) {
    if (!result.includes(value)) result.push(value);
  }
  return result;
}

function resolveRowTheme(
  expected: ScreenshotManifest['expected'],
  entries: ScreenshotManifestEntry[],
  state: string,
): string {
  const scenario = (expected ?? []).find((candidate) => candidate.state === state);
  if (scenario) return themeForScenario(scenario.theme, state);
  const entry = entries.find((candidate) => candidate.state === state);
  if (entry) return entryTheme(entry);
  return state.toLowerCase().endsWith('-dark') ? 'dark' : 'light';
}

function themeForScenario(theme: ExpectedScenarioTheme | undefined, state: string): string {
  if (theme === 'light' || theme === 'dark' || theme === 'both' || theme === 'any') {
    return theme;
  }
  return state.toLowerCase().endsWith('-dark') ? 'dark' : 'light';
}

function matrixCell(
  platform: ScreenshotPlatform,
  app: string,
  device: string,
  state: string,
  outcome: MatrixOutcome,
  entry: ScreenshotManifestEntry | null,
): MatrixCell {
  const display = matrixOutcomeDisplay(outcome);
  return {
    key: `${platform}/${app}/${device}/${state}`,
    device,
    state,
    outcome,
    label: display.label,
    cssClass: display.cssClass,
    entry,
  };
}

function uniqueSorted(values: string[]): string[] {
  return [...new Set(values)].sort((left, right) => left.localeCompare(right));
}
