import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';
import { ReportTimestampComponent } from './report-timestamp.component';

async function render(value: string | null | undefined) {
  TestBed.resetTestingModule();
  await TestBed.configureTestingModule({ imports: [ReportTimestampComponent] }).compileComponents();
  const fixture = TestBed.createComponent(ReportTimestampComponent);
  fixture.componentRef.setInput('value', value);
  fixture.detectChanges();
  return fixture;
}

describe('ReportTimestampComponent', () => {
  it('renders readable UTC text and exposes the exact original timestamp', async () => {
    const original = '2026-12-25T12:30:00+02:00';
    const fixture = await render(original);
    const element = fixture.nativeElement as HTMLElement;
    const time = element.querySelector('time');
    expect(time?.textContent?.trim()).toBe('Dec 25, 2026, 10:30 UTC');
    expect(time?.getAttribute('datetime')).toBe(original);
    expect(time?.getAttribute('title')).toBe(original);
    expect(element.querySelector('details summary')?.textContent).toContain('Exact UTC');
    expect(element.querySelector('code.timestamp-exact')?.textContent?.trim()).toBe(original);
  });

  it('shows unknown rather than a fabricated timestamp', async () => {
    const fixture = await render(null);
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('unknown');
    expect((fixture.nativeElement as HTMLElement).querySelector('time')).toBeNull();
    const invalid = await render('not-a-timestamp');
    expect((invalid.nativeElement as HTMLElement).textContent).toContain('unknown');
  });
});
