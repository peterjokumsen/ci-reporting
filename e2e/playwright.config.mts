import { defineConfig } from '@playwright/test';
export default defineConfig({
  testDir: './tests',
  use: { screenshot: 'on' },
  outputDir: '../dist/.playwright/screenshots',
});