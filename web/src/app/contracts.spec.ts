import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { validateDashboardReport } from './dashboard/dashboard-report';
import { validateManifest } from './manifest';

interface CompatibilityCase {
  id: string;
  schema: string;
  file: string;
  valid: boolean;
  notes?: string;
}

const contractsRoot = resolve(process.cwd(), '..', 'contracts');
const cases = (
  JSON.parse(readFileSync(resolve(contractsRoot, 'fixtures', 'compatibility.json'), 'utf8')) as {
    cases: CompatibilityCase[];
  }
).cases;

function readFixture(file: string): unknown {
  return JSON.parse(readFileSync(resolve(contractsRoot, file), 'utf8'));
}

describe('shared public compatibility fixtures', () => {
  it('keeps manifest fixtures aligned with the viewer validator', () => {
    const manifestCases = cases.filter((item) => item.schema === 'manifest');
    expect(manifestCases.length).toBeGreaterThanOrEqual(5);
    for (const testCase of manifestCases) {
      const result = validateManifest(readFixture(testCase.file));
      expect(result.valid, `${testCase.id}: ${result.errors.join('; ')}`).toBe(testCase.valid);
    }
  });

  it('keeps dashboard fixtures aligned with the viewer validator', () => {
    const dashboardCases = cases.filter((item) => item.schema === 'dashboard');
    expect(dashboardCases.length).toBeGreaterThanOrEqual(3);
    for (const testCase of dashboardCases) {
      const result = validateDashboardReport(readFixture(testCase.file));
      expect(result.valid, `${testCase.id}: ${result.errors.join('; ')}`).toBe(testCase.valid);
    }
  });

  it('covers valid legacy, missing-optional, additive not-compared and future-schema cases', () => {
    const ids = cases.map((item) => item.id);
    expect(ids).toEqual(
      expect.arrayContaining([
        'manifest-v0.5-legacy',
        'manifest-missing-optional',
        'manifest-v1-not-compared',
        'manifest-future-schema',
        'manifest-malformed',
        'dashboard-valid',
        'dashboard-missing-optional',
        'dashboard-future-schema',
        'report-config-valid',
        'report-config-invalid',
        'version-valid',
        'version-future-schema',
      ]),
    );
  });
});
