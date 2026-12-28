import { TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AppComponent } from './app.component';
import { summarizeEntries, type ScreenshotManifest, type ScreenshotManifestEntry } from './manifest';
import { ReportDataService } from './report-data.service';

const changed: ScreenshotManifestEntry = {
  platform: 'web',
  app: 'consumer-app',
  device: 'desktop',
  state: 'ready',
  status: 'changed',
  images: {
    current: 'images/current/consumer-app/desktop/ready.png',
    previous: 'images/previous/consumer-app/desktop/ready.png',
    diff: 'images/diff/consumer-app/desktop/ready.png',
  },
  diffPixels: 25,
  comparisonPixels: 100,
};
const added: ScreenshotManifestEntry = {
  platform: 'web',
  app: 'consumer-app',
  device: 'phone',
  state: 'ready',
  status: 'new',
  images: { current: 'images/current/consumer-app/phone/ready.png' },
};
const manifest: ScreenshotManifest = {
  schemaVersion: 1,
  generatedAt: '2026-12-25T10:00:00Z',
  baseline: { label: 'nightly baseline' },
  current: { runId: 9, commit: 'abc1234', branch: 'feature/viewer', pullRequest: 3 },
  summary: summarizeEntries([changed, added]),
  entries: [changed, added],
};

async function render(
  load: () => Promise<ScreenshotManifest> = async () => manifest,
): Promise<{ fixture: ReturnType<typeof TestBed.createComponent<AppComponent>>; component: AppComponent; element: HTMLElement }> {
  TestBed.resetTestingModule();
  await TestBed.configureTestingModule({
    imports: [AppComponent],
    providers: [{ provide: ReportDataService, useValue: { load: vi.fn(load) } }],
  }).compileComponents();
  const fixture = TestBed.createComponent(AppComponent);
  fixture.detectChanges();
  await fixture.whenStable();
  fixture.detectChanges();
  return {
    fixture,
    component: fixture.componentInstance,
    element: fixture.nativeElement as HTMLElement,
  };
}

afterEach(() => {
  window.history.replaceState(null, '', '/');
  TestBed.resetTestingModule();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('AppComponent viewer actions', () => {
  it('opens entries, navigates, switches modes and closes the viewer', async () => {
    const { fixture, component, element } = await render();
    component.setViewerMode('overlay');
    expect(component.state.viewerMode()).toBe('side-by-side');

    component.state.openEntry(changed, 'overlay');
    fixture.detectChanges();
    expect(component.state.viewerEntry()).toBe(changed);
    expect(component.state.viewerMode()).toBe('overlay');
    expect(component.state.viewerIndex()).toBe(0);
    expect(element.querySelector('[data-testid="lightbox"]')).not.toBeNull();

    component.state.stepViewer(1);
    fixture.detectChanges();
    expect(component.state.viewerEntry()).toBe(added);
    expect(component.state.viewerIndex()).toBe(1);
    component.state.stepViewer(1);
    expect(component.state.viewerEntry()).toBe(changed);
    component.state.stepViewer(-1);
    expect(component.state.viewerEntry()).toBe(added);

    component.setViewerMode('diff');
    expect(component.state.viewerMode()).toBe('current');
    component.setViewerMode('current');
    expect(component.state.viewerMode()).toBe('current');
    expect(component.state.isModeAvailable(added, 'overlay')).toBe(false);

    component.reducedMotion.set(true);
    component.state.openEntry(changed);
    fixture.detectChanges();
    expect(component.state.viewerMode()).toBe('side-by-side');
    component.reducedMotion.set(false);

    const trigger = element.querySelector<HTMLButtonElement>('.entry-card button');
    trigger?.focus();
    component.state.openEntry(changed);
    fixture.detectChanges();
    component.state.closeViewer();
    fixture.detectChanges();
    expect(component.state.viewerEntry()).toBeNull();
    await Promise.resolve();
    expect(element.querySelector('[data-testid="lightbox"]')).toBeNull();
  });

  it('guards single-entry navigation and viewer mode actions without an entry', async () => {
    const single: ScreenshotManifest = {
      ...manifest,
      entries: [changed],
      summary: summarizeEntries([changed]),
    };
    const { component } = await render(async () => single);
    component.state.stepViewer(1);
    expect(component.state.viewerEntry()).toBeNull();
    component.setViewerMode('diff');
    expect(component.state.viewerMode()).toBe('side-by-side');
    component.state.openEntry(changed);
    component.state.stepViewer(1);
    expect(component.state.viewerEntry()).toBe(changed);
  });

  it('restores screenshot links and modes from the URL with notices', async () => {
    window.history.replaceState(
      null,
      '',
      '/pr/42/?shot=web%2Fconsumer-app%2Fdesktop%2Fready&mode=overlay',
    );
    const { component } = await render();
    expect(component.state.viewerEntry()).toBe(changed);
    expect(component.state.viewerMode()).toBe('overlay');

    window.history.replaceState(
      null,
      '',
      '/pr/42/?shot=web%2Fconsumer-app%2Fdesktop%2Fready&mode=diff&status=new',
    );
    const hidden = await render();
    expect(hidden.component.state.viewerEntry()).not.toBeNull();
    expect(hidden.component.state.urlNotices().join(' ')).toContain('hidden by the active filters');

    window.history.replaceState(
      null,
      '',
      '/pr/42/?shot=web%2Fconsumer-app%2Fphone%2Fready&mode=overlay',
    );
    const unavailable = await render();
    expect(unavailable.component.state.viewerEntry()).toBe(added);
    expect(unavailable.component.state.urlNotices().join(' ')).toContain('unavailable');
  });

  it('copies screenshot links with clipboard success and fallback', async () => {
    const { component } = await render();
    component.state.openEntry(changed, 'overlay');

    const writeText = vi.fn().mockResolvedValue(undefined);
    const originalClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    try {
      await component.copyScreenshotLink();
      expect(writeText).toHaveBeenCalledTimes(1);
      expect(component.state.copyStatus()).toContain('Screenshot link copied');
      const copied = new URL(String(writeText.mock.calls[0][0]));
      expect(copied.searchParams.get('shot')).toBe('web/consumer-app/desktop/ready');
      expect(copied.searchParams.get('mode')).toBe('overlay');
    } finally {
      if (originalClipboard) {
        Object.defineProperty(navigator, 'clipboard', originalClipboard);
      } else {
        delete (navigator as unknown as { clipboard?: unknown }).clipboard;
      }
    }
    component.state.viewerEntry.set(null);
    await component.copyScreenshotLink();
    component.state.openEntry(changed);
    await component.copyScreenshotLink();
    expect(component.state.copyStatus()).toContain('Copy unavailable');
  });

  it('reports a manifest load error via string rejection', async () => {
    const { component } = await render(async () => {
      throw 'offline';
    });
    expect(component.state.error()).toBe('Could not load screenshot manifest.');
  });
});
