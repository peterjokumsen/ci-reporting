import { defineConfig } from '@playwright/test';

export default defineConfig({
  testDir: '.',
  testMatch: 'report.e2e.spec.ts',
  workers: 1,
  timeout: 180_000,
  use: {
    headless: true,
  },
});
