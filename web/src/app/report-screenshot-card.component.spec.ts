import { ComponentFixture, TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it } from 'vitest';
import type { ScreenshotManifestEntry } from './manifest';
import {
  ReportScreenshotCardComponent,
  type CardOpenEvent,
} from './report-screenshot-card.component';

const changed: ScreenshotManifestEntry = {
  platform: 'web',
  app: 'consumer-dashboard',
  device: 'desktop-chrome',
  state: 'populated',
  status: 'changed',
  images: {
    current: 'images/current/consumer-dashboard/desktop-chrome/populated.png',
    previous: 'images/previous/consumer-dashboard/desktop-chrome/populated.png',
    diff: 'images/diff/consumer-dashboard/desktop-chrome/populated.png',
  },
  diffPixels: 25,
  comparisonPixels: 100,
};

async function render(
  entry: ScreenshotManifestEntry,
  project: import('./manifest').ScreenshotProjectVisual | null = null,
): Promise<ComponentFixture<ReportScreenshotCardComponent>> {
  await TestBed.configureTestingModule({
    imports: [ReportScreenshotCardComponent],
  }).compileComponents();
  const fixture = TestBed.createComponent(ReportScreenshotCardComponent);
  fixture.componentRef.setInput('entry', entry);
  fixture.componentRef.setInput('project', project);
  fixture.detectChanges();
  return fixture;
}

afterEach(() => TestBed.resetTestingModule());

describe('ReportScreenshotCardComponent', () => {
  it('renders changed comparison previews, metrics and explicit viewer modes', async () => {
    const fixture = await render(changed);
    const element = fixture.nativeElement as HTMLElement;
    const events: CardOpenEvent[] = [];
    fixture.componentInstance.open.subscribe((event) => events.push(event));
    expect(element.querySelectorAll('.compare-figure')).toHaveLength(3);
    expect(
      Array.from(element.querySelectorAll('.compare-figure figcaption')).map((caption) =>
        caption.textContent?.trim(),
      ),
    ).toEqual(['Baseline', 'Current', 'Pixel diff']);
    expect(element.querySelector('.entry-card')?.getAttribute('data-layout')).toBe('desktop');
    expect(element.textContent).toContain('25 of 100 pixels changed (25.00%)');
    expect(element.textContent).toContain('Inspect comparison');
    const images = Array.from(element.querySelectorAll('img'));
    expect(images.every((image) => image.getAttribute('loading') === 'lazy')).toBe(true);

    element
      .querySelectorAll<HTMLButtonElement>('.compare-figure .image-button')
      .forEach((button) => button.click());
    element.querySelector<HTMLButtonElement>('.inspect-button')!.click();
    expect(events.map((event) => event.mode)).toEqual(['baseline', 'current', 'diff', undefined]);
    expect(events.every((event) => event.entry === changed)).toBe(true);
  });

  it('renders thumbnail cards for unchanged, new and removed entries and emits open', async () => {
    for (const status of ['unchanged', 'new', 'removed'] as const) {
      const entry: ScreenshotManifestEntry = {
        ...changed,
        status,
        images:
          status === 'removed'
            ? { previous: 'images/previous/consumer-dashboard/desktop-chrome/removed.png' }
            : { current: 'images/current/consumer-dashboard/desktop-chrome/state.png' },
        diffPixels: undefined,
        comparisonPixels: undefined,
      };
      const fixture = await render(entry);
      const element = fixture.nativeElement as HTMLElement;
      const events: CardOpenEvent[] = [];
      fixture.componentInstance.open.subscribe((event) => events.push(event));
      expect(element.querySelectorAll('.compare-figure')).toHaveLength(0);
      expect(element.querySelector('.status-badge')?.textContent).toContain(status);
      const thumbnail = element.querySelector<HTMLButtonElement>('.thumbnail-button');
      expect(thumbnail?.getAttribute('aria-label')).toContain('open viewer');
      thumbnail!.click();
      expect(events).toEqual([{ entry }]);
      expect(element.querySelector('img')?.getAttribute('loading')).toBe('lazy');
      TestBed.resetTestingModule();
    }
  });

  it('labels retained evidence and original capture provenance separately from the current run', async () => {
    const fixture = await render(changed, {
      app: 'consumer-dashboard',
      capture: {
        status: 'not-affected',
        scope: 'affected',
        complete: false,
        reason: 'current-capture-not-affected',
        run: { runId: 102, attempt: 1, commit: 'latest123' },
      },
      evidence: {
        retained: true,
        reason: 'current-capture-not-affected',
        run: { runId: 101, attempt: 2, commit: 'abcdef1234567890abcdef1234567890abcdef12' },
      },
    });
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('[data-testid="entry-retained"]')?.textContent).toContain(
      'Retained',
    );
    const provenance = element.querySelector('[data-testid="entry-provenance"]')?.textContent ?? '';
    expect(provenance).toContain('run #101');
    expect(provenance).toContain('attempt 2');
    expect(provenance).toContain('commit abcdef123456');
    expect(provenance).toContain('current-capture-not-affected');
    expect(provenance).not.toContain('run #102');
  });

  it('marks mobile captures for responsive card layout and preserves full image aspect ratios', async () => {
    const fixture = await render({ ...changed, platform: 'web', device: 'mobile-390' });
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('.entry-card')?.getAttribute('data-layout')).toBe('mobile');
    const images = Array.from(element.querySelectorAll('img'));
    expect(images.length).toBe(3);
  });
});

describe('ReportScreenshotCardComponent not-compared evidence', () => {
  it('renders current-only evidence with explicit baseline state and no comparison assets', async () => {
    const entry: ScreenshotManifestEntry = {
      ...changed,
      app: 'beta-app',
      status: 'not-compared',
      comparisonStatus: 'awaiting-baseline',
      comparisonReason: 'no-prior-baseline',
      images: { current: 'images/current/beta-app/desktop-chrome/populated.png' },
      diffPixels: undefined,
      comparisonPixels: undefined,
    };
    const fixture = await render(entry);
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelectorAll('.compare-figure')).toHaveLength(0);
    expect(element.querySelector('.status-badge')?.textContent).toContain('not compared');
    expect(element.querySelector('[data-testid="not-compared-reason"]')?.textContent).toContain(
      'awaiting-baseline',
    );
    expect(element.querySelector('[data-testid="not-compared-reason"]')?.textContent).toContain(
      'Only the current screenshot is available',
    );
    expect(element.querySelector('img')?.getAttribute('src')).toContain('current/');
    expect(element.querySelector('img')?.getAttribute('src')).not.toContain('diff/');
  });
});
