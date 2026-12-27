// Playwright proof-of-concept: generate screenshots for ci-report.
import { test, expect } from '@playwright/test';

test('home screenshot', async ({ page }) => {
  await page.goto('https://example.com');
  await expect(page).toHaveTitle(/Example Domain/);
  await page.screenshot({ path: 'home.png' });
});
