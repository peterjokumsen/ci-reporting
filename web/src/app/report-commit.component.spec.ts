import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';
import { ReportCommitComponent } from './report-commit.component';

async function render(sha: string | null | undefined) {
  TestBed.resetTestingModule();
  await TestBed.configureTestingModule({ imports: [ReportCommitComponent] }).compileComponents();
  const fixture = TestBed.createComponent(ReportCommitComponent);
  fixture.componentRef.setInput('sha', sha);
  fixture.detectChanges();
  return fixture;
}

describe('ReportCommitComponent', () => {
  const fullSha = 'f9e8d7c6b5a4938271605f4e3d2c1b0a99887766';

  it('renders a short commit with accessible, copyable full SHA disclosure', async () => {
    const fixture = await render(fullSha);
    const element = fixture.nativeElement as HTMLElement;
    const short = element.querySelector('code.commit-short');
    expect(short?.textContent?.trim()).toBe('f9e8d7c6b5a4');
    expect(short?.getAttribute('title')).toBe(fullSha);
    const details = element.querySelector('details.commit-details');
    expect(details?.querySelector('summary')?.getAttribute('aria-label')).toContain(fullSha);
    expect(details?.querySelector('code.commit-full')?.textContent?.trim()).toBe(fullSha);
  });

  it('renders short legacy SHAs directly and truthful unavailable states', async () => {
    const short = await render('head456');
    expect((short.nativeElement as HTMLElement).querySelector('code.commit-short')?.textContent).toContain(
      'head456',
    );
    expect((short.nativeElement as HTMLElement).querySelector('details')).toBeNull();
    const missing = await render(null);
    expect((missing.nativeElement as HTMLElement).textContent).toContain('unavailable');
    expect((missing.nativeElement as HTMLElement).querySelector('code')).toBeNull();
  });
});
