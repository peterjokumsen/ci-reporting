import { chromium, expect, test, type Browser, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { createServer, type Server } from 'node:http';
import { copyFileSync, existsSync, readFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, extname, join, normalize, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const themeStorageKey = 'ci-screenshot-report-theme';
const png = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Wl2nS8AAAAASUVORK5CYII=',
  'base64',
);

const MIME_TYPES: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.png': 'image/png',
  '.svg': 'image/svg+xml',
  '.ico': 'image/x-icon',
};

test.describe.configure({ mode: 'serial' });

let tempRoot = '';
let siteDir = '';
let server: Server;
let browser: Browser;
let page: Page;
let baseUrl = '';

function run(command: string, args: string[]): string {
  return execFileSync(command, args, {
    cwd: repoRoot,
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  });
}

function startStaticServer(root: string): Promise<string> {
  server = createServer((request, response) => {
    try {
      const pathname = decodeURIComponent(new URL(request.url ?? '/', 'http://127.0.0.1').pathname);
      const relative = normalize(pathname).replace(/^([/\\])+/, '');
      if (relative.startsWith('..')) {
        response.writeHead(400).end('bad path');
        return;
      }
      const target = resolve(root, relative);
      if (!target.startsWith(resolve(root))) {
        response.writeHead(400).end('bad path');
        return;
      }
      const file =
        pathname.endsWith('/') || !extname(pathname) ? join(target, 'index.html') : target;
      const body = readFileSync(file);
      response.writeHead(200, {
        'content-type': MIME_TYPES[extname(file)] ?? 'application/octet-stream',
      });
      response.end(body);
    } catch {
      response.writeHead(404, { 'content-type': 'text/plain' }).end('not found');
    }
  });
  return new Promise((resolveUrl) => {
    server.listen(0, '127.0.0.1', () => {
      const address = server.address();
      if (!address || typeof address === 'string') {
        throw new Error('Could not bind static test server');
      }
      resolveUrl(`http://127.0.0.1:${address.port}`);
    });
  });
}

test.beforeAll(async () => {
  tempRoot = mkdtempSync(join(tmpdir(), 'ci-report-e2e-'));
  const currentDir = join(tempRoot, 'current');
  mkdirSync(join(currentDir, 'consumer-app', 'desktop'), { recursive: true });
  mkdirSync(join(currentDir, 'consumer-app', 'phone'), { recursive: true });
  writeFileSync(join(currentDir, 'consumer-app', 'desktop', 'ready.png'), png);
  writeFileSync(join(currentDir, 'consumer-app', 'phone', 'ready.png'), png);

  const expectedCoveragePath = join(tempRoot, 'expected-coverage.json');
  writeFileSync(
    expectedCoveragePath,
    JSON.stringify(
      {
        expected: [
          {
            platform: 'web',
            app: 'consumer-app',
            device: 'desktop',
            state: 'ready',
            theme: 'light',
          },
          {
            platform: 'web',
            app: 'consumer-app',
            device: 'phone',
            state: 'ready',
            theme: 'light',
          },
          {
            platform: 'web',
            app: 'consumer-app',
            device: 'tablet',
            state: 'ready',
            theme: 'light',
          },
        ],
      },
      null,
      2,
    ),
  );
  const metadataPath = join(tempRoot, 'metadata.json');
  writeFileSync(
    metadataPath,
    JSON.stringify({
      baseline: { label: 'e2e baseline' },
      capture: { status: 'succeeded', scope: 'full', complete: true },
      comparison: { status: 'compared', complete: true },
    }),
  );

  run('pnpm', ['--dir', join(repoRoot, 'web'), 'build']);
  const releaseTag = 'v0.1.0-e2e';
  const releaseDir = join(tempRoot, 'release');
  run('bash', [
    join(repoRoot, 'scripts', 'package-viewer.sh'),
    releaseTag,
    join(repoRoot, 'web', 'dist', 'browser'),
    releaseDir,
  ]);
  const viewerArchive = join(releaseDir, `ci-report-viewer-${releaseTag}.tar.gz`);
  const checksumFile = `${viewerArchive}.sha256`;
  const checksumLine = readFileSync(checksumFile, 'utf8').trim();
  const expectedChecksum = createHash('sha256').update(readFileSync(viewerArchive)).digest('hex');
  expect(checksumLine).toContain(expectedChecksum);
  const appDir = join(tempRoot, 'viewer');
  mkdirSync(appDir, { recursive: true });
  run('tar', ['-xzf', viewerArchive, '-C', appDir]);
  expect(existsSync(join(appDir, 'index.html'))).toBe(true);
  const viewerVersion = JSON.parse(readFileSync(join(appDir, 'version.json'), 'utf8'));
  expect(viewerVersion).toEqual({ version: releaseTag, manifestSchemaVersion: 1 });
  const reportDir = join(tempRoot, 'report');
  run('go', [
    'run',
    './cmd/ci-report',
    'build',
    '--current',
    currentDir,
    '--app-dir',
    appDir,
    '--expected-coverage',
    expectedCoveragePath,
    '--metadata',
    metadataPath,
    '--output',
    reportDir,
  ]);
  copyFileSync(
    join(repoRoot, 'examples', 'consumer-repo', '.github', 'ci-report', 'dashboard.json'),
    join(reportDir, 'dashboard.json'),
  );
  siteDir = join(tempRoot, 'site');
  run('go', [
    'run',
    './cmd/ci-report',
    'assemble',
    '--report',
    reportDir,
    '--output',
    siteDir,
    '--kind',
    'pr',
    '--pr-number',
    '42',
    '--run-url',
    'https://github.com/example-org/example-app/actions/runs/1',
    '--updated-at',
    '2026-12-28T00:00:00Z',
  ]);

  baseUrl = await startStaticServer(siteDir);
  browser = await chromium.launch();
  page = await browser.newPage();
});

test.afterAll(async () => {
  await page?.close().catch(() => undefined);
  await browser?.close().catch(() => undefined);
  await new Promise<void>((resolveClose) => {
    if (!server) {
      resolveClose();
      return;
    }
    server.close(() => resolveClose());
  });
  if (tempRoot) rmSync(tempRoot, { recursive: true, force: true });
});

test('renders the assembled production report and shares theme storage with the landing page', async () => {
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(error.message));

  await page.goto(`${baseUrl}/pr/42/`);
  await page.waitForSelector('#dashboard-overview-title');
  await expect(page.locator('#dashboard-overview-title')).toContainText('Overview');
  await expect(page.locator('body')).toContainText('Consumer build and tests');
  await page.locator('[data-testid="nav-screenshots"]').click();
  await page.waitForSelector('.matrix-table');
  await expect(page.locator('.matrix-table')).toContainText('Missing');
  await expect(page.locator('[data-testid="expected-coverage-count"]')).toContainText(
    '3 scenarios',
  );

  await page.locator('[data-testid="view-gallery"]').click();
  await page.waitForSelector('.entry-card img');
  await expect
    .poll(() => page.locator('.entry-card img').first().evaluate((image) => (image as HTMLImageElement).naturalWidth))
    .toBeGreaterThan(0);
  await page.locator('.entry-card button').first().click();
  await expect(page.locator('[data-testid="lightbox"]')).toBeVisible();
  await page.locator('[data-testid="lightbox"] button', { hasText: 'Close' }).click();
  await expect(page.locator('[data-testid="lightbox"]')).toHaveCount(0);

  await page.locator('[data-testid="report-theme-dark"]').click();
  await expect
    .poll(() => page.evaluate((key) => localStorage.getItem(key), themeStorageKey))
    .toBe('dark');

  await page.goto(`${baseUrl}/`);
  await expect(page.locator('a[href="pr/42/"]')).toContainText('PR #42');
  await expect(page.locator('a[href="pr/42/"]')).toContainText('Example consumer CI report');
  await expect
    .poll(() => page.evaluate(() => document.documentElement.getAttribute('data-report-theme')))
    .toBe('dark');
  await expect
    .poll(() => page.evaluate((key) => localStorage.getItem(key), themeStorageKey))
    .toBe('dark');
  expect(errors).toEqual([]);
});
