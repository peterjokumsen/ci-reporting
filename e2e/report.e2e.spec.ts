import { chromium, expect, test, type Browser, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { createServer, type Server } from 'node:http';
import { copyFileSync, cpSync, existsSync, readFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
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
let longRepository = '';

function run(command: string, args: string[]): string {
  return execFileSync(command, args, {
    cwd: repoRoot,
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  });
}

function startStaticServer(root: string, prefix = '/ci-reporting'): Promise<string> {
  server = createServer((request, response) => {
    try {
      const requestPath = decodeURIComponent(
        new URL(request.url ?? '/', 'http://127.0.0.1').pathname,
      );
      if (requestPath !== prefix && !requestPath.startsWith(`${prefix}/`)) {
        response.writeHead(404, { 'content-type': 'text/plain' }).end('not found');
        return;
      }
      const pathname = requestPath.slice(prefix.length) || '/';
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
      resolveUrl(`http://127.0.0.1:${address.port}${prefix}`);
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
      baseline: {
        label: 'e2e baseline',
        run: {
          runId: 2,
          runUrl: 'https://github.com/example-org/example-app/actions/runs/2',
          commit: 'abcdefabcdefabcdefabcdefabcdefabcdefabcd',
          branch: 'main',
          capturedAt: '2026-12-27T10:00:00Z',
          status: 'succeeded',
          scope: 'full',
        },
      },
      current: {
        runId: 1,
        runUrl: 'https://github.com/example-org/example-app/actions/runs/1',
        commit: '1111111111111111111111111111111111111111',
        branch: 'feature/example-report',
        pullRequest: 42,
        capturedAt: '2026-12-28T00:00:00Z',
        status: 'succeeded',
        scope: 'full',
      },
      capture: { status: 'succeeded', scope: 'full', complete: true },
      comparison: { status: 'compared', complete: true },
    }),
  );
  const comparisonDir = join(tempRoot, 'comparison');
  const changedAssetDir = join(comparisonDir, 'changes', 'consumer-app', 'desktop', 'ready');
  mkdirSync(changedAssetDir, { recursive: true });
  writeFileSync(join(changedAssetDir, 'previous.png'), png);
  writeFileSync(join(changedAssetDir, 'current.png'), png);
  writeFileSync(join(changedAssetDir, 'diff.png'), png);
  const resultsPath = join(comparisonDir, 'results.json');
  writeFileSync(
    resultsPath,
    JSON.stringify({
      baseline: { label: 'e2e baseline', directory: null, screenshotCount: 1 },
      current: { directory: currentDir, screenshotCount: 2 },
      scope: { apps: ['consumer-app'] },
      summary: { changed: 1, new: 0, removed: 0, unchanged: 1, current: 2, baseline: 1 },
      changed: [
        {
          app: 'consumer-app',
          device: 'desktop',
          state: 'ready',
          key: 'consumer-app/desktop/ready',
          anchor: 'change-consumer-app-desktop-ready',
          diffPixels: 1,
          comparisonPixels: 1,
          previous: { width: 1, height: 1 },
          current: { width: 1, height: 1 },
          assets: {
            previous: 'changes/consumer-app/desktop/ready/previous.png',
            current: 'changes/consumer-app/desktop/ready/current.png',
            diff: 'changes/consumer-app/desktop/ready/diff.png',
          },
        },
      ],
      newScreenshots: [],
      removed: [],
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
    '--results',
    resultsPath,
    '--diff-dir',
    comparisonDir,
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

  const minimalEvidence = join(tempRoot, 'minimal-evidence');
  mkdirSync(minimalEvidence, { recursive: true });
  writeFileSync(
    join(minimalEvidence, 'run.json'),
    JSON.stringify({
      id: 700,
      run_attempt: 2,
      html_url: 'https://github.com/acme/widgets/actions/runs/700',
      event: 'push',
      name: 'build',
      display_title: 'minimal build',
      status: 'completed',
      conclusion: 'failure',
      head_sha: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
      head_branch: 'main',
      run_started_at: '2026-12-28T10:00:00Z',
      updated_at: '2026-12-28T10:02:00Z',
    }),
  );
  writeFileSync(
    join(minimalEvidence, 'jobs.json'),
    JSON.stringify({
      jobs: [
        {
          id: 1,
          name: 'lint',
          status: 'completed',
          conclusion: 'success',
          started_at: '2026-12-28T10:00:00Z',
          completed_at: '2026-12-28T10:00:30Z',
          html_url: 'https://github.com/acme/widgets/actions/runs/700/job/1',
        },
        {
          id: 2,
          name: 'unit-tests',
          status: 'completed',
          conclusion: 'failure',
          started_at: '2026-12-28T10:00:00Z',
          completed_at: '2026-12-28T10:01:00Z',
          html_url: 'https://github.com/acme/widgets/actions/runs/700/job/2',
        },
      ],
    }),
  );
  const minimalReportDir = join(tempRoot, 'minimal-report');
  run('go', ['run', './cmd/ci-report', 'build', '--app-dir', appDir, '--output', minimalReportDir]);
  run('go', [
    'run',
    './cmd/ci-report',
    'dashboard',
    '--evidence',
    minimalEvidence,
    '--manifest',
    join(minimalReportDir, 'manifest.json'),
    '--output',
    join(minimalReportDir, 'dashboard.json'),
    '--repository',
    'acme/widgets',
    '--generated-at',
    '2026-12-28T10:05:00Z',
  ]);
  const minimalSiteDir = join(tempRoot, 'minimal-site');
  run('go', [
    'run',
    './cmd/ci-report',
    'assemble',
    '--report',
    minimalReportDir,
    '--output',
    minimalSiteDir,
    '--site',
    siteDir,
    '--kind',
    'nightly',
    '--run-url',
    'https://github.com/acme/widgets/actions/runs/700',
    '--updated-at',
    '2026-12-28T10:05:00Z',
  ]);
  siteDir = minimalSiteDir;

  longRepository = `organisation-with-long-name/${'repository-'.repeat(12)}application`;
  const longReportDir = join(tempRoot, 'long-report');
  cpSync(reportDir, longReportDir, { recursive: true });
  const longDashboard = JSON.parse(readFileSync(join(longReportDir, 'dashboard.json'), 'utf8'));
  longDashboard.repository = longRepository;
  writeFileSync(join(longReportDir, 'dashboard.json'), JSON.stringify(longDashboard, null, 2));
  const longSiteDir = join(tempRoot, 'long-site');
  run('go', [
    'run',
    './cmd/ci-report',
    'assemble',
    '--site',
    siteDir,
    '--report',
    longReportDir,
    '--output',
    longSiteDir,
    '--kind',
    'pr',
    '--pr-number',
    '43',
    '--run-url',
    'https://github.com/organisation-with-long-name/widgets/actions/runs/43',
    '--updated-at',
    '2026-12-28T00:01:00Z',
  ]);

  const legacyReportDir = join(tempRoot, 'legacy-report');
  cpSync(reportDir, legacyReportDir, { recursive: true });
  rmSync(join(legacyReportDir, 'dashboard.json'), { force: true });
  rmSync(join(legacyReportDir, 'meta.json'), { force: true });
  const legacyManifest = JSON.parse(readFileSync(join(legacyReportDir, 'manifest.json'), 'utf8'));
  delete legacyManifest.baseline;
  delete legacyManifest.current;
  delete legacyManifest.capture;
  delete legacyManifest.comparison;
  writeFileSync(join(legacyReportDir, 'manifest.json'), JSON.stringify(legacyManifest, null, 2));
  const legacySiteDir = join(tempRoot, 'legacy-site');
  run('go', [
    'run',
    './cmd/ci-report',
    'assemble',
    '--site',
    longSiteDir,
    '--report',
    legacyReportDir,
    '--output',
    legacySiteDir,
    '--kind',
    'pr',
    '--pr-number',
    '44',
    '--updated-at',
    '2026-12-28T00:02:00Z',
  ]);
  siteDir = legacySiteDir;

  const nxReportDir = join(tempRoot, 'nx-report');
  cpSync(reportDir, nxReportDir, { recursive: true });
  const nxDashboard = JSON.parse(readFileSync(join(nxReportDir, 'dashboard.json'), 'utf8'));
  nxDashboard.nx.status = 'available';
  nxDashboard.nx.reason = null;
  nxDashboard.nx.executionMode = 'local';
  nxDashboard.nx.executionReason = 'Local Nx execution.';
  nxDashboard.nx.aggregate.tasksAvailable = true;
  nxDashboard.nx.aggregate.total = 2;
  nxDashboard.nx.aggregate.passed = 2;
  nxDashboard.nx.aggregate.failed = 0;
  nxDashboard.nx.aggregate.known = 0;
  nxDashboard.scope.mode = 'affected';
  nxDashboard.scope.reason = 'pr-cumulative';
  for (const side of [nxDashboard.scope.incremental, nxDashboard.scope.cumulative]) {
    side.mode = 'affected';
    side.status = 'planned';
    side.planStatus = 'planned';
    side.reason = 'pr-cumulative';
    side.targets = ['build'];
    side.taskCount = 1;
    side.affectedProjects = ['consumer-app'];
    side.affectedProjectCount = 1;
    side.affectedProjectsKnown = true;
  }
  nxDashboard.scope.overlap = {
    available: true,
    overlapProjectCount: 1,
    cumulativeOnlyProjectCount: 0,
    cumulativeOnlyProjects: [],
  };
  writeFileSync(join(nxReportDir, 'dashboard.json'), JSON.stringify(nxDashboard, null, 2));
  const nxSiteDir = join(tempRoot, 'nx-site');
  run('go', [
    'run',
    './cmd/ci-report',
    'assemble',
    '--site',
    siteDir,
    '--report',
    nxReportDir,
    '--output',
    nxSiteDir,
    '--kind',
    'pr',
    '--pr-number',
    '45',
    '--updated-at',
    '2026-12-28T00:03:00Z',
  ]);
  siteDir = nxSiteDir;

  const zeroTaskReportDir = join(tempRoot, 'zero-task-report');
  cpSync(reportDir, zeroTaskReportDir, { recursive: true });
  const zeroTaskDashboard = JSON.parse(readFileSync(join(zeroTaskReportDir, 'dashboard.json'), 'utf8'));
  zeroTaskDashboard.noAffected = true;
  zeroTaskDashboard.nx = nxDashboard.nx;
  zeroTaskDashboard.scope = {
    ...nxDashboard.scope,
    mode: 'affected',
    reason: 'no-affected-tasks',
    incremental: {
      ...nxDashboard.scope.incremental,
      status: 'planned',
      planStatus: 'planned',
      reason: 'no-affected-tasks',
      targets: [],
      taskCount: 0,
      affectedProjects: [],
      affectedProjectCount: 0,
      affectedProjectsKnown: true,
    },
    cumulative: {
      ...nxDashboard.scope.cumulative,
      status: 'planned',
      planStatus: 'planned',
      reason: 'no-affected-tasks',
      targets: [],
      taskCount: 0,
      affectedProjects: [],
      affectedProjectCount: 0,
      affectedProjectsKnown: true,
    },
    overlap: {
      available: true,
      overlapProjectCount: 0,
      cumulativeOnlyProjectCount: 0,
      cumulativeOnlyProjects: [],
    },
  };
  zeroTaskDashboard.nx.aggregate.total = 0;
  zeroTaskDashboard.nx.aggregate.passed = 0;
  writeFileSync(join(zeroTaskReportDir, 'dashboard.json'), JSON.stringify(zeroTaskDashboard, null, 2));
  const zeroTaskSiteDir = join(tempRoot, 'zero-task-site');
  run('go', [
    'run',
    './cmd/ci-report',
    'assemble',
    '--site',
    siteDir,
    '--report',
    zeroTaskReportDir,
    '--output',
    zeroTaskSiteDir,
    '--kind',
    'pr',
    '--pr-number',
    '46',
    '--updated-at',
    '2026-12-28T00:04:00Z',
  ]);
  siteDir = zeroTaskSiteDir;
  cpSync(reportDir, join(siteDir, 'standalone'), { recursive: true });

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

test('captures deterministic viewer states across viewports and themes', async () => {
  const screenshotRoot = join(repoRoot, 'dist', '.playwright', 'screenshots');
  rmSync(screenshotRoot, { recursive: true, force: true });
  const expectedCoverage = JSON.parse(
    readFileSync(join(repoRoot, '.github', 'ci-report', 'expected-coverage.json'), 'utf8'),
  ) as {
    expected: Array<{
      platform: string;
      app: string;
      device: string;
      state: string;
      theme: 'light' | 'dark';
    }>;
  };
  const devices = [
    { name: 'desktop-1280', viewport: { width: 1280, height: 900 } },
    { name: 'mobile-390', viewport: { width: 390, height: 844 } },
  ];
  const states = ['overview', 'matrix', 'comparison'] as const;
  const themes = ['light', 'dark'] as const;
  const expectedKeys = new Set(
    expectedCoverage.expected.map(
      (scenario) => `${scenario.app}/${scenario.device}/${scenario.state}/${scenario.theme}`,
    ),
  );
  for (const device of devices) {
    for (const theme of themes) {
      for (const state of states) {
        const stateName = `${state}-${theme}`;
        const context = await browser.newContext({
          viewport: device.viewport,
          deviceScaleFactor: 1,
          locale: 'en-US',
          timezoneId: 'UTC',
          colorScheme: theme,
          reducedMotion: 'reduce',
        });
        await context.addInitScript(
          ({ key, value }: { key: string; value: string }) => {
            localStorage.setItem(key, value);
          },
          { key: themeStorageKey, value: theme },
        );
        const capturePage = await context.newPage();
        if (state === 'overview') {
          await capturePage.goto(`${baseUrl}/pr/42/`);
          await capturePage.waitForSelector('#dashboard-overview-title');
        } else if (state === 'matrix') {
          await capturePage.goto(`${baseUrl}/pr/42/?view=matrix`);
          await capturePage.waitForSelector('#dashboard-overview-title');
          await capturePage.locator('[data-testid="nav-screenshots"]').click();
          await capturePage.waitForSelector('.matrix-table');
        } else {
          await capturePage.goto(
            `${baseUrl}/pr/42/?shot=web%2Fconsumer-app%2Fdesktop%2Fready&mode=side-by-side`,
          );
          await capturePage.waitForSelector('[data-testid="lightbox"]');
          await expect
            .poll(() =>
              capturePage
                .locator('[data-testid="lightbox"] img')
                .first()
                .evaluate((image) => (image as HTMLImageElement).naturalWidth),
            )
            .toBeGreaterThan(0);
        }
        await expect
          .poll(() =>
            capturePage.evaluate(() =>
              document.documentElement.getAttribute('data-report-theme'),
            ),
          )
          .toBe(theme);
        await capturePage.evaluate(() => document.fonts.ready);
        await capturePage.addStyleTag({
          content:
            '*, *::before, *::after { animation: none !important; transition: none !important; caret-color: transparent !important; }',
        });
        const target = join(
          screenshotRoot,
          'ci-report-viewer',
          device.name,
          `${stateName}.png`,
        );
        mkdirSync(dirname(target), { recursive: true });
        await capturePage.screenshot({
          path: target,
          fullPage: state !== 'comparison',
          animations: 'disabled',
          caret: 'hide',
          scale: 'css',
        });
        const key = `ci-report-viewer/${device.name}/${stateName}/${theme}`;
        expect(expectedKeys.has(key)).toBe(true);
        await context.close();
      }
    }
  }
  for (const scenario of expectedCoverage.expected) {
    expect(
      existsSync(
        join(
          screenshotRoot,
          scenario.app,
          scenario.device,
          `${scenario.state}.png`,
        ),
      ),
    ).toBe(true);
  }
});

test('renders the assembled production report and shares theme storage with the landing page', async () => {
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(error.message));

  await page.goto(`${baseUrl}/pr/42/`);
  await page.waitForSelector('#dashboard-overview-title');
  await expect(page.locator('#dashboard-overview-title')).toContainText('Overview');
  await expect(page.locator('h1')).toContainText('example-org/example-app');
  await expect(page).toHaveTitle(/Overview · example-org\/example-app/);
  await expect(page.locator('body')).toContainText('Consumer build and tests');
  await expect(page.locator('code.commit-short').first()).toContainText('111111111111');
  await expect(
    page.locator('details.commit-details code').first(),
  ).toContainText('1111111111111111111111111111111111111111');
  await expect(page.locator('time[datetime="2026-12-28T00:00:00Z"]').first()).toContainText(
    'Dec 28, 2026, 00:00 UTC',
  );
  await expect(page.locator('[data-link-group="workflow"]')).toContainText('Workflow run');
  await expect(page.locator('[data-link-group="reports"]')).toContainText('CI report site');
  await expect(page.locator('[data-testid="summary-gate"]')).toContainText('required passed');
  await expect(page.locator('[data-testid="summary-tests"]')).toContainText(
    '24 of 24 tests passed',
  );
  await expect(page.locator('[data-testid="summary-visual"]')).toContainText('0 changed');
  await expect(
    page.locator('[data-testid="summary-coverage"] [role="progressbar"]').first(),
  ).toHaveAttribute('aria-valuenow', '86.5');
  await page
    .locator('.summary-actions button', { hasText: 'Screenshot changes' })
    .click();
  await page.waitForSelector('[data-testid="filter-toolbar"]');
  await expect(page.locator('[data-testid="view-changes"]')).toHaveAttribute('aria-pressed', 'true');
  await page.goto(`${baseUrl}/pr/42/`);
  await page.waitForSelector('#dashboard-overview-title');
  await page.locator('[data-testid="nav-screenshots"]').click();
  await page.waitForSelector('.matrix-table');
  await expect(page.locator('#screenshots-section-title')).toContainText('Screenshots');
  await expect(page.locator('h1')).toHaveCount(1);
  await expect(page.locator('ci-report-theme-selector')).toHaveCount(1);
  await expect(page).toHaveTitle(/Screenshots · example-org\/example-app/);
  await expect(page.locator('.provenance-status-grid')).toContainText('Capture');
  await expect(page.locator('.provenance-status-grid')).toContainText('Comparison');
  await expect(page.locator('.provenance-status-grid')).toContainText('Baseline');
  await expect(page.locator('details.provenance-details > summary')).toContainText(
    'Report status details',
  );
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
  await expect(page.locator('h1')).toContainText('acme/widgets');
  await expect(page).toHaveTitle(/acme\/widgets/);
  await expect(page.locator('h3 a[href="pr/42/"]')).toContainText('PR #42');
  await expect(page.locator('h3 a[href="pr/42/"]')).toContainText('Example consumer CI report');
  const reportCard = page.locator('.report-card', { has: page.locator('a[href="pr/42/"]') });
  await expect(reportCard.locator('.status-pill')).toContainText('success');
  await expect(reportCard).toContainText('Candidate');
  await expect(
    reportCard.locator('code[title="1111111111111111111111111111111111111111"]'),
  ).toContainText('111111111111');
  await expect(reportCard.locator('details.meta-details code')).toContainText(
    '1111111111111111111111111111111111111111',
  );
  await expect(reportCard).toContainText('feature/example-report');
  await expect(reportCard.locator('time')).not.toHaveCount(0);
  await expect(reportCard).toContainText('Screenshots');
  await expect(reportCard.locator('a', { hasText: 'Open report' })).toHaveAttribute(
    'href',
    'pr/42/',
  );
  await expect(reportCard.locator('a', { hasText: 'Workflow run #1001' })).toBeVisible();
  await expect
    .poll(() => page.evaluate(() => document.documentElement.getAttribute('data-report-theme')))
    .toBe('dark');
  await expect
    .poll(() => page.evaluate((key) => localStorage.getItem(key), themeStorageKey))
    .toBe('dark');

  await page.goto(`${baseUrl}/pr/42/?shot=web%2Fconsumer-app%2Fdesktop%2Fready&mode=side-by-side`);
  await page.waitForSelector('[data-testid="lightbox"]');
  await expect(page).toHaveTitle(/Screenshots · example-org\/example-app/);
  await expect(page.locator('[data-testid="lightbox"]')).toBeVisible();
  await expect(page.locator('.viewer-figure figcaption')).toHaveText(['Baseline', 'Current']);
  await expect(page.locator('.url-mutability-note')).toHaveCount(2);
  await expect(page.locator('[aria-label="Baseline provenance"] code.commit-short')).toContainText(
    'abcdefabcdef',
  );
  await expect(page.locator('[aria-label="Current run provenance"] time').first()).toContainText(
    'Dec 28, 2026, 00:00 UTC',
  );
  const fullShaSummary = page.locator('details.commit-details summary').first();
  await fullShaSummary.focus();
  await page.keyboard.press('Enter');
  await expect(page.locator('details.commit-details').first()).toHaveAttribute('open', '');

  await page.goto(`${baseUrl}/pr/43/`);
  await page.waitForSelector('#dashboard-overview-title');
  await expect(page.locator('h1')).toContainText(longRepository);
  await expect(page).toHaveTitle(new RegExp(`Overview · ${longRepository.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}`));

  await page.goto(`${baseUrl}/pr/44/`);
  await page.waitForSelector('#screenshots-section-title');
  await expect(page.locator('h1')).toContainText('CI Report Dashboard');
  await expect(page.locator('.shell-subtitle')).toContainText('repository metadata unavailable');
  await expect(page).toHaveTitle(/^Screenshots — CI Report Dashboard$/);
  const legacyProvenance = page.locator('[aria-label="Current run provenance"]');
  await expect(legacyProvenance).toContainText('unavailable');
  await expect(legacyProvenance.locator('code.commit-short')).toHaveCount(0);
  await expect(legacyProvenance.locator('time')).toHaveCount(0);
  expect(errors).toEqual([]);
});

test('keeps long consumer repository names within mobile viewport', async () => {
  const context = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const mobilePage = await context.newPage();
  await mobilePage.goto(`${baseUrl}/pr/43/`);
  await mobilePage.waitForSelector('#dashboard-overview-title');
  await expect(mobilePage.locator('h1')).toContainText(longRepository);
  const overflow = await mobilePage.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(1);
  await context.close();
});

test('keeps mobile header spacing compact between title, theme, navigation and content', async () => {
  const context = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const mobilePage = await context.newPage();
  for (const path of ['/pr/42/', '/pr/43/']) {
    await mobilePage.goto(`${baseUrl}${path}`);
    await mobilePage.waitForSelector('#dashboard-overview-title');
    const spacing = await mobilePage.evaluate(() => {
      const rect = (selector: string) => {
        const element = document.querySelector(selector);
        if (!element) throw new Error(`Missing ${selector}`);
        const box = element.getBoundingClientRect();
        return { top: box.top, bottom: box.bottom };
      };
      const subtitle = rect('.shell-subtitle');
      const theme = rect('ci-report-theme-selector');
      const nav = rect('.shell-nav');
      const content = rect('ci-dashboard-overview');
      return {
        subtitleToTheme: theme.top - subtitle.bottom,
        themeToNav: nav.top - theme.bottom,
        navToContent: content.top - nav.bottom,
      };
    });
    expect(spacing.subtitleToTheme).toBeGreaterThanOrEqual(8);
    expect(spacing.subtitleToTheme).toBeLessThanOrEqual(16);
    expect(spacing.themeToNav).toBeGreaterThanOrEqual(8);
    expect(spacing.themeToNav).toBeLessThanOrEqual(16);
    expect(spacing.navToContent).toBeGreaterThanOrEqual(16);
    expect(spacing.navToContent).toBeLessThanOrEqual(32);
  }
  await context.close();
});

test('supports report index links, section deep links, history and safe fallbacks under a base path', async () => {
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(error.message));

  await page.goto(`${baseUrl}/pr/42/?section=quality&view=changes&status=changed`);
  await page.waitForSelector('#dashboard-quality-title');
  await expect(page.locator('[data-testid="nav-quality"]')).toHaveAttribute('aria-current', 'page');
  await expect(page).toHaveTitle(/Tests & quality · example-org\/example-app/);
  expect(new URL(page.url()).pathname).toBe('/ci-reporting/pr/42/');
  expect(new URL(page.url()).searchParams.get('view')).toBe('changes');
  expect(new URL(page.url()).searchParams.get('status')).toBe('changed');

  await page.locator('[data-testid="nav-screenshots"]').click();
  await page.waitForSelector('[data-testid="filter-toolbar"]');
  await expect(page.locator('[data-testid="nav-screenshots"]')).toHaveAttribute('aria-current', 'page');
  await expect(page).toHaveTitle(/Screenshots · example-org\/example-app/);
  await expect(page.locator('[data-testid="view-changes"]')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('[data-testid="active-filters"]')).toContainText('Status: changed');
  expect(new URL(page.url()).searchParams.get('section')).toBe('screenshots');

  await page.goBack();
  await page.waitForSelector('#dashboard-quality-title');
  await expect(page.locator('[data-testid="nav-quality"]')).toHaveAttribute('aria-current', 'page');
  await page.goForward();
  await page.waitForSelector('[data-testid="filter-toolbar"]');
  await expect(page.locator('[data-testid="nav-screenshots"]')).toHaveAttribute('aria-current', 'page');

  await page.goto(`${baseUrl}/pr/42/?section=not-a-section&view=changes&status=changed`);
  await page.waitForSelector('#dashboard-overview-title');
  await expect(page.locator('[data-testid="navigation-notices"]')).toContainText(
    'Unknown section "not-a-section" was ignored; showing Overview.',
  );
  const fallbackUrl = new URL(page.url());
  expect(fallbackUrl.searchParams.get('section')).toBe('overview');
  expect(fallbackUrl.searchParams.get('view')).toBe('changes');
  expect(fallbackUrl.searchParams.get('status')).toBe('changed');
  await page.locator('[data-testid="nav-screenshots"]').click();
  await page.waitForSelector('[data-testid="filter-toolbar"]');
  await expect(page.locator('[data-testid="view-changes"]')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('[data-testid="active-filters"]')).toContainText('Status: changed');

  await page.locator('[data-testid="report-index-link"]').click();
  await page.waitForSelector('h1');
  await expect(page).toHaveURL(`${baseUrl}/`);
  await expect(page.locator('h1')).toContainText('acme/widgets');

  await page.goto(`${baseUrl}/nightly/`);
  await page.waitForSelector('#dashboard-overview-title');
  await expect(page.locator('[data-testid="report-index-link"]')).toHaveAttribute(
    'href',
    '/ci-reporting/',
  );

  await page.goto(`${baseUrl}/standalone/`);
  await page.waitForSelector('#dashboard-overview-title');
  await expect(page.locator('h1')).toContainText('example-org/example-app');
  await expect(page.locator('[data-testid="report-index-link"]')).toHaveCount(0);
  expect(errors).toEqual([]);
});

test('hides non-applicable sections, keeps Nx and zero-task evidence, and preserves gate conclusions', async () => {
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(error.message));

  await page.goto(`${baseUrl}/pr/42/`);
  await page.waitForSelector('#dashboard-overview-title');
  await expect(page.locator('[data-testid="nav-nx"]')).toHaveCount(0);
  await expect(page.locator('[data-testid="nav-affected"]')).toHaveCount(1);
  await expect(page.locator('body')).not.toContainText('Nx execution');

  await page.goto(`${baseUrl}/nightly/`);
  await page.waitForSelector('#dashboard-overview-title');
  await expect(page.locator('[data-testid="nav-nx"]')).toHaveCount(0);
  await expect(page.locator('[data-testid="nav-affected"]')).toHaveCount(0);
  await expect(page.locator('#dashboard-overview-title')).toContainText('failure');
  await expect(page.locator('body')).toContainText('unit-tests');
  await expect(page.locator('[data-testid="summary-gate"]')).toContainText('failure');
  await expect(page.locator('[data-testid="summary-gate"]')).toContainText(
    '0 of 1 required passed',
  );
  await expect(page.locator('[data-testid="summary-tests"]')).toContainText('No test records');
  await expect(page.locator('[data-testid="summary-visual"]')).not.toContainText('0 changed');
  await expect(page.locator('[data-testid="summary-coverage"]')).toContainText('No coverage groups');

  await page.goto(`${baseUrl}/nightly/?section=nx&view=matrix`);
  await page.waitForSelector('#dashboard-overview-title');
  await expect(page.locator('[data-testid="navigation-notices"]')).toContainText(
    'Nx execution is not applicable to this report; showing Overview.',
  );
  expect(new URL(page.url()).searchParams.get('section')).toBe('overview');
  expect(new URL(page.url()).searchParams.get('view')).toBe('matrix');

  await page.goto(`${baseUrl}/pr/45/`);
  await page.waitForSelector('#dashboard-overview-title');
  await expect(page.locator('[data-testid="nav-nx"]')).toHaveCount(1);
  await expect(page.locator('[data-testid="nav-affected"]')).toHaveCount(1);
  await page.locator('[data-testid="nav-nx"]').click();
  await page.waitForSelector('#dashboard-nx-title');
  await expect(page.locator('body')).toContainText('Local Nx execution.');
  await page.locator('[data-testid="nav-affected"]').click();
  await page.waitForSelector('#dashboard-affected-title');
  await expect(page.locator('body')).toContainText('consumer-app');

  await page.goto(`${baseUrl}/pr/46/`);
  await page.waitForSelector('#dashboard-overview-title');
  await expect(page.locator('[data-testid="nav-nx"]')).toHaveCount(1);
  await expect(page.locator('[data-testid="nav-affected"]')).toHaveCount(1);
  await expect(page.locator('body')).toContainText('None — verified no affected tasks');
  await page.locator('[data-testid="nav-affected"]').click();
  await page.waitForSelector('#dashboard-affected-title');
  await expect(page.locator('body')).toContainText('Verified empty affected scope (0 projects)');
  expect(errors).toEqual([]);
});

test('renders minimal generic dashboard from arbitrary evidence without optional integrations', async () => {
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(error.message));

  await page.goto(`${baseUrl}/nightly/`);
  await page.waitForSelector('#dashboard-overview-title');
  await expect(page.locator('#dashboard-overview-title')).toContainText('failure');
  await expect(page.locator('body')).toContainText('build #700 · attempt 2');
  await expect(page.locator('body')).toContainText('unit-tests');
  await expect(page.locator('body')).toContainText('lint');
  await expect(page.locator('body')).toContainText('1m 0s');
  await expect(page.locator('body')).toContainText(
    'Derived from the source workflow run conclusion',
  );
  await expect(page.locator('a[href="https://github.com/acme/widgets/actions/runs/700"]').first()).toBeVisible();
  await page.goto(`${baseUrl}/`);
  await expect(page.locator('h3 a[href="nightly/"]')).toContainText('minimal build');
  expect(errors).toEqual([]);
});
