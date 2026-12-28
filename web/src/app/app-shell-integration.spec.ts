import { TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it } from 'vitest';
import { AppComponent } from './app.component';
import { REPORT_THEME_ATTRIBUTE, REPORT_THEME_STORAGE_KEY } from './report-theme';

afterEach(() => {
  TestBed.resetTestingModule();
  localStorage.removeItem(REPORT_THEME_STORAGE_KEY);
  document.documentElement.removeAttribute(REPORT_THEME_ATTRIBUTE);
  document.documentElement.style.colorScheme = '';
});

describe('AppComponent shared shell integration', () => {
  it('renders the application shell and persists theme selection', async () => {
    await TestBed.configureTestingModule({ imports: [AppComponent] }).compileComponents();
    const fixture = TestBed.createComponent(AppComponent);
    fixture.detectChanges();

    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('ci-app-shell')).not.toBeNull();
    expect(element.querySelector('[data-testid="nav-overview"]')).not.toBeNull();

    const darkButton = element.querySelector<HTMLButtonElement>('[data-testid="report-theme-dark"]');
    darkButton!.click();
    fixture.detectChanges();

    expect(fixture.componentInstance.themePreference()).toBe('dark');
    expect(document.documentElement.getAttribute(REPORT_THEME_ATTRIBUTE)).toBe('dark');
    expect(localStorage.getItem(REPORT_THEME_STORAGE_KEY)).toBe('dark');
  });
});
