import { TestBed } from '@angular/core/testing';
import { describe, expect, it } from 'vitest';
import { AppShellComponent } from './app-shell.component';

describe('AppShellComponent', () => {
  it('renders repository identity, navigation, current state and availability', async () => {
    await TestBed.configureTestingModule({ imports: [AppShellComponent] }).compileComponents();
    const fixture = TestBed.createComponent(AppShellComponent);
    fixture.componentRef.setInput('activeSection', 'overview');
    fixture.componentRef.setInput('dashboardAvailable', true);
    fixture.componentRef.setInput('screenshotsAvailable', false);
    fixture.componentRef.setInput('repository', 'example-org/example-app');
    fixture.componentRef.setInput('indexHref', '/ci-reporting/');
    fixture.componentRef.setInput('visibleSections', [
      'overview',
      'quality',
      'screenshots',
    ]);
    fixture.componentRef.setInput('themePreference', 'system');
    const selected: string[] = [];
    fixture.componentInstance.sectionChange.subscribe((value) => selected.push(value));
    fixture.detectChanges();

    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('h1')?.textContent).toContain('example-org/example-app');
    expect(element.querySelector('.shell-subtitle')?.textContent).toContain(
      'CI dashboard and screenshot report',
    );
    expect(
      element.querySelector('[data-testid="nav-overview"]')?.getAttribute('aria-current'),
    ).toBe('page');
    expect(element.querySelector('[data-testid="nav-screenshots"]')?.textContent).toContain(
      'unavailable',
    );
    expect(element.querySelectorAll('[data-testid^="report-theme-"]')).toHaveLength(3);
    expect(element.querySelector('[data-testid="report-index-link"]')?.getAttribute('href')).toBe(
      '/ci-reporting/',
    );
    expect(element.querySelector('[data-testid="nav-nx"]')).toBeNull();
    expect(element.querySelector('[data-testid="nav-affected"]')).toBeNull();

    element.querySelector<HTMLButtonElement>('[data-testid="nav-quality"]')!.click();
    expect(selected).toEqual(['quality']);
  });

  it('keeps one consistent header and theme control for screenshots and supports long names', async () => {
    await TestBed.configureTestingModule({ imports: [AppShellComponent] }).compileComponents();
    const fixture = TestBed.createComponent(AppShellComponent);
    fixture.componentRef.setInput('activeSection', 'screenshots');
    fixture.componentRef.setInput('screenshotsAvailable', true);
    const longName = `organisation-with-a-very-long-name/${'repository-'.repeat(12)}name`;
    fixture.componentRef.setInput('repository', longName);
    fixture.componentRef.setInput('themePreference', 'dark');
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelectorAll('h1')).toHaveLength(1);
    expect(element.querySelector('h1')?.textContent).toContain(longName);
    expect(element.querySelectorAll('ci-report-theme-selector')).toHaveLength(1);
    expect(element.querySelectorAll('[data-testid^="report-theme-"]')).toHaveLength(3);
  });

  it('uses a truthful generic fallback when repository metadata is absent', async () => {
    await TestBed.configureTestingModule({ imports: [AppShellComponent] }).compileComponents();
    const fixture = TestBed.createComponent(AppShellComponent);
    fixture.componentRef.setInput('activeSection', 'screenshots');
    fixture.componentRef.setInput('screenshotsAvailable', true);
    fixture.componentRef.setInput('themePreference', 'system');
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('h1')?.textContent).toContain('CI Report Dashboard');
    expect(element.querySelector('.shell-subtitle')?.textContent).toContain(
      'repository metadata unavailable',
    );
    expect(element.textContent).not.toContain('ci-reporting');
    expect(element.querySelector('[data-testid="report-index-link"]')).toBeNull();
  });
});
