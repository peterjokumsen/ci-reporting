import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';
import { DashboardLinksComponent } from './dashboard-links.component';

describe('DashboardLinksComponent', () => {
  it('groups workflow, report/artifact and analysis links logically and filters unsafe URLs', async () => {
    await TestBed.configureTestingModule({ imports: [DashboardLinksComponent] }).compileComponents();
    const fixture = TestBed.createComponent(DashboardLinksComponent);
    fixture.componentRef.setInput('heading', 'Links');
    fixture.componentRef.setInput('links', [
      {
        label: 'Workflow run',
        url: 'https://github.com/org/repo/actions/runs/1',
        kind: 'run',
      },
      {
        label: 'Build job',
        url: 'https://github.com/org/repo/actions/runs/1/job/2',
        kind: 'job',
      },
      {
        label: 'Report artifact',
        url: 'https://github.com/org/repo/actions/runs/1/artifacts/3',
        kind: 'artifact',
      },
      {
        label: 'Published report',
        url: 'https://org.github.io/repo/pr/1/',
        kind: 'pages',
      },
      { label: 'Nx Cloud', url: 'https://cloud.nx.app/run/4', kind: 'cloud' },
      { label: 'Docs', url: 'https://example.test/docs', kind: 'docs' },
      { label: 'Unsafe', url: 'javascript:alert(1)', kind: 'run' },
    ]);
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('h3')?.textContent).toContain('Links');
    expect(element.querySelector('[data-link-group="workflow"]')?.textContent).toContain('Workflow run');
    expect(element.querySelector('[data-link-group="workflow"]')?.textContent).toContain('Build job');
    expect(element.querySelector('[data-link-group="reports"]')?.textContent).toContain(
      'Report artifact',
    );
    expect(element.querySelector('[data-link-group="reports"]')?.textContent).toContain(
      'Published report',
    );
    expect(element.querySelector('[data-link-group="analysis"]')?.textContent).toContain(
      'Nx Cloud',
    );
    expect(element.textContent).not.toContain('Unsafe');
    expect(element.querySelector('a[href^="javascript:"]')).toBeNull();
  });

  it('renders nothing when no safe links exist', async () => {
    await TestBed.configureTestingModule({ imports: [DashboardLinksComponent] }).compileComponents();
    const fixture = TestBed.createComponent(DashboardLinksComponent);
    fixture.componentRef.setInput('links', [
      { label: 'Bad', url: 'not-a-url', kind: 'run' },
    ]);
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).querySelector('section')).toBeNull();
  });
});
