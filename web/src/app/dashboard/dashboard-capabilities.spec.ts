import { describe, expect, it } from 'vitest';
import { isAffectedApplicable, isNxApplicable } from './dashboard-capabilities';
import {
  GREEN_DASHBOARD_FIXTURE,
  NO_AFFECTED_DASHBOARD_FIXTURE,
  PARTIAL_DASHBOARD_FIXTURE,
  makeDashboardFixture,
} from './fixtures';

describe('dashboard capability detection', () => {
  const nonApplicable = makeDashboardFixture({
    nx: { status: 'not-applicable' },
    scope: {
      incremental: {
        status: 'not-applicable',
        planStatus: 'not-applicable',
        targets: [],
        taskCount: null,
        affectedProjects: [],
        affectedProjectCount: null,
        affectedProjectsKnown: false,
      },
      cumulative: {
        status: 'not-applicable',
        planStatus: 'not-applicable',
        targets: [],
        taskCount: null,
        affectedProjects: [],
        affectedProjectCount: null,
        affectedProjectsKnown: false,
      },
      overlap: {
        available: false,
        overlapProjectCount: null,
        cumulativeOnlyProjectCount: null,
        cumulativeOnlyProjects: [],
      },
    },
  });

  it('hides capabilities only when the report explicitly marks them not applicable', () => {
    expect(isNxApplicable(nonApplicable)).toBe(false);
    expect(isAffectedApplicable(nonApplicable)).toBe(false);
    expect(isNxApplicable(GREEN_DASHBOARD_FIXTURE)).toBe(true);
    expect(isAffectedApplicable(GREEN_DASHBOARD_FIXTURE)).toBe(true);
    expect(isNxApplicable(NO_AFFECTED_DASHBOARD_FIXTURE)).toBe(true);
    expect(isAffectedApplicable(NO_AFFECTED_DASHBOARD_FIXTURE)).toBe(true);
  });

  it('never infers non-applicability from partial, unknown or absent metadata', () => {
    expect(isNxApplicable(PARTIAL_DASHBOARD_FIXTURE)).toBe(true);
    expect(isAffectedApplicable(PARTIAL_DASHBOARD_FIXTURE)).toBe(true);
    expect(
      isNxApplicable(
        makeDashboardFixture({
          nx: { status: 'unknown', reason: null, aggregate: { tasksAvailable: false } },
        }),
      ),
    ).toBe(true);
    expect(
      isAffectedApplicable(
        makeDashboardFixture({
          scope: {
            incremental: {
              status: 'not-applicable',
              planStatus: 'not-applicable',
              affectedProjectsKnown: false,
            },
            cumulative: {
              status: 'unknown',
              planStatus: 'unknown',
            },
          },
        }),
      ),
    ).toBe(true);
  });

  it('retains applicable non-Nx project evidence even when scope sides say not-applicable', () => {
    expect(
      isAffectedApplicable(
        makeDashboardFixture({
          scope: {
            incremental: {
              status: 'not-applicable',
              planStatus: 'not-applicable',
              affectedProjects: ['consumer-web'],
              affectedProjectsKnown: false,
              taskCount: null,
              targets: [],
            },
            cumulative: {
              status: 'not-applicable',
              planStatus: 'not-applicable',
              affectedProjects: [],
              affectedProjectsKnown: false,
              taskCount: null,
              targets: [],
            },
          },
        }),
      ),
    ).toBe(true);
  });
});
