import type { DashboardReport, DashboardScopeSide } from './dashboard-report';

function hasAffectedProjectEvidence(side: DashboardScopeSide): boolean {
  return (
    side.affectedProjects.length > 0 ||
    side.affectedProjectsKnown ||
    side.affectedProjectCount !== null ||
    side.taskCount !== null ||
    side.targets.length > 0
  );
}

/**
 * Nx is non-applicable only when the report explicitly says so. Missing,
 * partial or unknown Nx metadata keeps the section visible with its truthful
 * unavailable/partial state.
 */
export function isNxApplicable(report: DashboardReport): boolean {
  return report.nx.status !== 'not-applicable';
}

/**
 * Affected-project scoping is non-applicable only when both scope sides are
 * explicitly marked not-applicable and no project/task evidence is retained.
 * Applicable non-Nx project data always keeps the section visible.
 */
export function isAffectedApplicable(report: DashboardReport): boolean {
  const sides = [report.scope.incremental, report.scope.cumulative];
  const explicitlyNotApplicable = sides.every(
    (side) => side.status === 'not-applicable' && side.planStatus === 'not-applicable',
  );
  if (!explicitlyNotApplicable) return true;
  if (sides.some(hasAffectedProjectEvidence)) return true;
  const overlap = report.scope.overlap;
  if (
    overlap.available ||
    overlap.overlapProjectCount !== null ||
    overlap.cumulativeOnlyProjectCount !== null ||
    overlap.cumulativeOnlyProjects.length > 0
  ) {
    return true;
  }
  return false;
}
