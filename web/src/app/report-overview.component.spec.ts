import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';
import { summarizeEntries, type ScreenshotManifest } from './manifest';
import { ReportOverviewComponent } from './report-overview.component';

const fullSha = 'f9e8d7c6b5a4938271605f4e3d2c1b0a99887766';

function makeManifest(overrides: Partial<ScreenshotManifest> = {}): ScreenshotManifest {
  return {
    schemaVersion: 1,
    generatedAt: '2026-12-25T12:00:00Z',
    baseline: {
      label: 'nightly run #100',
      run: {
        runId: 100,
        runUrl: 'https://github.com/example-org/example-app/actions/runs/100',
        commit: fullSha,
        branch: 'main',
        capturedAt: '2026-12-24T09:30:00Z',
        status: 'succeeded',
        scope: 'full',
      },
    },
    current: {
      runId: 101,
      runUrl: 'https://github.com/example-org/example-app/actions/runs/101',
      commit: 'abc1234',
      branch: 'feat/metadata',
      pullRequest: 42,
      capturedAt: '2026-12-25T11:00:00Z',
      status: 'succeeded',
      scope: 'full',
    },
    capture: { status: 'succeeded', scope: 'full', complete: true },
    comparison: { status: 'compared', complete: true },
    summary: summarizeEntries([]),
    entries: [],
    ...overrides,
  };
}

async function render(manifest: ScreenshotManifest) {
  TestBed.resetTestingModule();
  await TestBed.configureTestingModule({ imports: [ReportOverviewComponent] }).compileComponents();
  const fixture = TestBed.createComponent(ReportOverviewComponent);
  fixture.componentRef.setInput('manifest', manifest);
  fixture.detectChanges();
  return fixture;
}

describe('ReportOverviewComponent', () => {
  it('renders compact baseline/current provenance with readable dates and short/full SHAs', async () => {
    const fixture = await render(makeManifest());
    const element = fixture.nativeElement as HTMLElement;
    expect(element.textContent).toContain('Capture');
    expect(element.textContent).toContain('Succeeded');
    expect(element.textContent).toContain('Compared');
    expect(element.textContent).toContain('nightly run #100');
    expect(
      element.querySelector('[aria-label="Baseline provenance"] code.commit-short')?.textContent?.trim(),
    ).toBe('f9e8d7c6b5a4');
    expect(
      element.querySelector('[aria-label="Baseline provenance"] code.commit-full')?.textContent?.trim(),
    ).toBe(fullSha);
    expect(element.querySelector('time[datetime="2026-12-25T11:00:00Z"]')?.textContent).toContain(
      'Dec 25, 2026, 11:00 UTC',
    );
    expect(
      element.querySelector('time[datetime="2026-12-24T09:30:00Z"]')?.getAttribute('title'),
    ).toBe('2026-12-24T09:30:00Z');
    expect(element.querySelector('a[href*="runs/101"]')).not.toBeNull();
    expect(element.querySelectorAll('details.provenance-details').length).toBe(1);
    expect(element.textContent).toContain('Report status details');
  });

  it('keeps missing legacy metadata truthful without fabricated hashes or dates', async () => {
    const fixture = await render(
      makeManifest({
        baseline: undefined,
        current: undefined,
        capture: undefined,
        comparison: undefined,
      }),
    );
    const element = fixture.nativeElement as HTMLElement;
    expect(element.textContent).toContain('Awaiting baseline');
    expect(element.textContent).toContain('Unknown');
    expect(element.textContent).not.toContain('f9e8d7c6b5a4');
    expect(element.querySelector('[aria-label="Baseline provenance"] code.commit-short')).toBeNull();
    expect(element.querySelector('[aria-label="Current run provenance"] time')).toBeNull();
    expect(element.querySelector('[aria-label="Baseline provenance"] time')).toBeNull();
  });
});
