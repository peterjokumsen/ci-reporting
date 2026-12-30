import { chromium, expect, test, type Browser, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { createServer, type Server } from 'node:http';
import { copyFileSync, cpSync, existsSync, readFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, extname, join, normalize, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { deflateSync } from 'node:zlib';

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const themeStorageKey = 'ci-screenshot-report-theme';

function crc32(buffer: Buffer): number {
  let crc = 0xffffffff;
  for (const byte of buffer) {
    crc ^= byte;
    for (let bit = 0; bit < 8; bit += 1) {
      crc = (crc >>> 1) ^ (0xedb88320 & -(crc & 1));
    }
  }
  return (crc ^ 0xffffffff) >>> 0;
}

function pngChunk(type: string, data: Buffer): Buffer {
  const typeBytes = Buffer.from(type, 'ascii');
  const length = Buffer.alloc(4);
  length.writeUInt32BE(data.length);
  const checksum = Buffer.alloc(4);
  checksum.writeUInt32BE(crc32(Buffer.concat([typeBytes, data])));
  return Buffer.concat([length, typeBytes, data, checksum]);
}

function makePng(width: number, height: number): Buffer {
  const stride = 1 + width * 3;
  const raw = Buffer.alloc(stride * height);
  for (let y = 0; y < height; y += 1) {
    const row = y * stride;
    raw[row] = 0;
    for (let x = 0; x < width; x += 1) {
      const offset = row + 1 + x * 3;
      const header = y < Math.min(64, height) || (x < Math.min(32, width) && y < height / 2);
      raw[offset] = header ? 27 : 226;
      raw[offset + 1] = header ? 75 : 232;
      raw[offset + 2] = header ? 170 : 240;
    }
  }
  const header = Buffer.alloc(13);
  header.writeUInt32BE(width, 0);
  header.writeUInt32BE(height, 4);
  header[8] = 8;
  header[9] = 2;
  return Buffer.concat([
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
    pngChunk('IHDR', header),
    pngChunk('IDAT', deflateSync(raw)),
    pngChunk('IEND', Buffer.alloc(0)),
  ]);
}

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
  const desktopPng = makePng(1280, 800);
  const mobilePng = makePng(390, 844);
  mkdirSync(join(currentDir, 'consumer-app', 'desktop'), { recursive: true });
  mkdirSync(join(currentDir, 'consumer-app', 'phone'), { recursive: true });
  writeFileSync(join(currentDir, 'consumer-app', 'desktop', 'ready.png'), desktopPng);
  writeFileSync(join(currentDir, 'consumer-app', 'desktop', 'secondary.png'), desktopPng);
  writeFileSync(join(currentDir, 'consumer-app', 'desktop', 'new-state.png'), desktopPng);
  writeFileSync(join(currentDir, 'consumer-app', 'phone', 'ready.png'), mobilePng);
  writeFileSync(join(currentDir, 'consumer-app', 'phone', 'onboarding.png'), mobilePng);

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
  const writeAssets = (relativeDir: string, data: Buffer, includeDiff: boolean): void => {
    const dir = join(comparisonDir, relativeDir);
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, 'previous.png'), data);
    writeFileSync(join(dir, 'current.png'), data);
    if (includeDiff) writeFileSync(join(dir, 'diff.png'), data);
  };
  writeAssets('changes/consumer-app/desktop/ready', desktopPng, true);
  writeAssets('changes/consumer-app/desktop/secondary', desktopPng, true);
  writeAssets('changes/consumer-app/phone/onboarding', mobilePng, true);
  mkdirSync(join(comparisonDir, 'removed', 'consumer-app', 'desktop'), { recursive: true });
  writeFileSync(
    join(comparisonDir, 'removed', 'consumer-app', 'desktop', 'removed-state.png'),
    desktopPng,
  );
  const resultsPath = join(comparisonDir, 'results.json');
  writeFileSync(
    resultsPath,
    JSON.stringify({
      baseline: { label: 'e2e baseline', directory: null, screenshotCount: 4 },
      current: { directory: currentDir, screenshotCount: 5 },
      scope: { apps: ['consumer-app'] },
      summary: { changed: 3, new: 1, removed: 1, unchanged: 1, current: 5, baseline: 4 },
      changed: [
        {
          app: 'consumer-app',
          device: 'desktop',
          state: 'ready',
          key: 'consumer-app/desktop/ready',
          anchor: 'change-consumer-app-desktop-ready',
          diffPixels: 1,
          comparisonPixels: 100,
          previous: { width: 1280, height: 800 },
          current: { width: 1280, height: 800 },
          assets: {
            previous: 'changes/consumer-app/desktop/ready/previous.png',
            current: 'changes/consumer-app/desktop/ready/current.png',
            diff: 'changes/consumer-app/desktop/ready/diff.png',
          },
        },
        {
          app: 'consumer-app',
          device: 'desktop',
          state: 'secondary',
          key: 'consumer-app/desktop/secondary',
          anchor: 'change-consumer-app-desktop-secondary',
          diffPixels: 50,
          comparisonPixels: 100,
          previous: { width: 1280, height: 800 },
          current: { width: 1280, height: 800 },
          assets: {
            previous: 'changes/consumer-app/desktop/secondary/previous.png',
            current: 'changes/consumer-app/desktop/secondary/current.png',
            diff: 'changes/consumer-app/desktop/secondary/diff.png',
          },
        },
        {
          app: 'consumer-app',
          device: 'phone',
          state: 'onboarding',
          key: 'consumer-app/phone/onboarding',
          anchor: 'change-consumer-app-phone-onboarding',
          diffPixels: 25,
          comparisonPixels: 100,
          previous: { width: 390, height: 844 },
          current: { width: 390, height: 844 },
          assets: {
            previous: 'changes/consumer-app/phone/onboarding/previous.png',
            current: 'changes/consumer-app/phone/onboarding/current.png',
            diff: 'changes/consumer-app/phone/onboarding/diff.png',
          },
        },
      ],
      newScreenshots: [
        {
          app: 'consumer-app',
          device: 'desktop',
          state: 'new-state',
          key: 'consumer-app/desktop/new-state',
          anchor: 'new-consumer-app-desktop-new-state',
          asset: '',
        },
      ],
      removed: [
        {
          app: 'consumer-app',
          device: 'desktop',
          state: 'removed-state',
          key: 'consumer-app/desktop/removed-state',
          anchor: 'removed-consumer-app-desktop-removed-state',
          asset: 'removed/consumer-app/desktop/removed-state.png',
        },
      ],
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

test('renders responsive Changes/Gallery layout, filtering, sorting and comparison viewer', async () => {
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  const local = await context.newPage();
  const errors: string[] = [];
  local.on('pageerror', (error) => errors.push(error.message));

  await local.goto(`${baseUrl}/pr/42/?section=screenshots&view=changes`);
  await local.waitForSelector('[data-testid="filter-toolbar"]');
  await expect(local.locator('[data-testid="view-changes"]')).toHaveAttribute('aria-pressed', 'true');
  await expect(local.locator('[data-testid="result-count"]')).toContainText(
    'Showing 5 changed/new/removed of 6 matching screenshots',
  );
  await expect(local.locator('[data-testid="result-count"]')).toContainText(
    '1 unchanged hidden in Changes view',
  );
  await expect(local.locator('.changes-summary')).toContainText('3 changed · 1 new · 1 removed');
  await expect(local.locator('.entry-card')).toHaveCount(5);
  await expect(local.locator('.entry-card[data-status="unchanged"]')).toHaveCount(0);

  const desktopChanged = local
    .locator('.entry-card[data-status="changed"][data-layout="desktop"]')
    .first();
  await expect(desktopChanged.locator('.compare-figure figcaption')).toHaveText([
    'Baseline',
    'Current',
    'Pixel diff',
  ]);
  const desktopImage = desktopChanged.locator('.compare-figure img').first();
  await expect
    .poll(() => desktopImage.evaluate((image) => (image as HTMLImageElement).naturalWidth))
    .toBeGreaterThan(0);
  const desktopMetrics = await desktopImage.evaluate((image) => {
    const img = image as HTMLImageElement;
    const rect = img.getBoundingClientRect();
    return { width: rect.width, height: rect.height, naturalWidth: img.naturalWidth, naturalHeight: img.naturalHeight };
  });
  expect(desktopMetrics.width).toBeGreaterThan(300);
  expect(
    Math.abs(
      desktopMetrics.width / desktopMetrics.height -
        desktopMetrics.naturalWidth / desktopMetrics.naturalHeight,
    ),
  ).toBeLessThan(0.05);

  const mobileCard = local
    .locator('.entry-card[data-status="changed"][data-layout="mobile"]')
    .first();
  await expect(mobileCard).toBeVisible();
  const mobileWidth = await mobileCard.evaluate((element) => element.getBoundingClientRect().width);
  expect(mobileWidth).toBeLessThan(560);
  const mobileImage = mobileCard.locator('.compare-figure img').first();
  await expect
    .poll(() => mobileImage.evaluate((image) => (image as HTMLImageElement).naturalWidth))
    .toBeGreaterThan(0);
  const mobileMetrics = await mobileImage.evaluate((image) => {
    const img = image as HTMLImageElement;
    const rect = img.getBoundingClientRect();
    return { width: rect.width, height: rect.height, naturalWidth: img.naturalWidth, naturalHeight: img.naturalHeight };
  });
  expect(
    Math.abs(
      mobileMetrics.width / mobileMetrics.height -
        mobileMetrics.naturalWidth / mobileMetrics.naturalHeight,
    ),
  ).toBeLessThan(0.05);

  await local.locator('[data-testid="unchanged-toggle"]').click();
  await expect(local.locator('.entry-card')).toHaveCount(6);
  await expect(local.locator('[data-testid="result-count"]')).toContainText(
    'Showing 6 of 6 screenshots',
  );
  await expect(local.locator('.entry-card[data-status="unchanged"]')).toHaveCount(1);

  await local.locator('[data-testid="view-gallery"]').click();
  await local.waitForSelector('.gallery-grid');
  await expect(local.locator('[data-testid="view-gallery"]')).toHaveAttribute('aria-pressed', 'true');
  await expect(local.locator('.gallery-grid .entry-card')).toHaveCount(6);

  await local.goto(`${baseUrl}/pr/42/?section=screenshots&view=changes&sort=largest-change`);
  await local.waitForSelector('[data-testid="filter-toolbar"]');
  await expect(local.locator('[data-testid="sort-order"]')).toHaveValue('largest-change');
  await expect(local.locator('.entry-card[data-status="changed"] h3').first()).toContainText(
    'secondary',
  );

  await local.goto(`${baseUrl}/pr/42/?section=screenshots&view=changes&status=new`);
  await local.waitForSelector('[data-testid="filter-toolbar"]');
  await expect(local.locator('.entry-card')).toHaveCount(1);
  await expect(local.locator('.entry-card')).toHaveAttribute('data-status', 'new');
  await expect(local.locator('[data-testid="active-filters"]')).toContainText('Status: new');

  await local.goto(
    `${baseUrl}/pr/42/?section=screenshots&view=changes&status=changed&sort=largest-change`,
  );
  await local.waitForSelector('[data-testid="filter-toolbar"]');
  await local.locator('.entry-card .inspect-button').first().click();
  await local.waitForSelector('[data-testid="lightbox"]');
  const dialog = local.locator('[data-testid="lightbox"]');
  await expect(dialog.locator('.viewer-figure figcaption')).toHaveText(['Baseline', 'Current']);
  const stageBox = await dialog.locator('.viewer-stage').boundingBox();
  expect(stageBox?.height ?? 0).toBeGreaterThan(260);
  await expect(dialog.locator('.viewer-downloads a')).toHaveCount(3);
  await dialog.getByRole('button', { name: 'Zoom in' }).click();
  await expect(dialog.locator('.viewer-zoom')).toContainText('1.25');
  await dialog.getByRole('button', { name: 'Pixel diff' }).click();
  await expect(dialog.locator('.viewer-figure figcaption')).toHaveText(['Pixel diff']);
  await dialog.getByRole('button', { name: 'Overlay slider' }).click();
  await expect(dialog.locator('[data-testid="overlay-controls"]')).toBeVisible();
  await expect(dialog.locator('.viewer-figure figcaption')).toHaveText([
    'Overlay — Baseline / Current',
  ]);
  await expect(dialog.locator('input[type="range"]')).toHaveCount(1);
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(local.locator('[data-testid="lightbox"]')).toHaveCount(0);

  await local.goto(`${baseUrl}/pr/42/?section=screenshots&view=changes&status=new`);
  await local.waitForSelector('[data-testid="filter-toolbar"]');
  await local.locator('.entry-card .image-button').first().click();
  await expect(local.locator('[data-testid="lightbox"]')).toContainText(
    'New screenshot — no baseline is available yet.',
  );
  await expect(
    local.locator('[data-testid="lightbox"]').getByRole('button', { name: 'Baseline only' }),
  ).toBeDisabled();
  await local.locator('[data-testid="lightbox"]').getByRole('button', { name: 'Close', exact: true }).click();

  await local.goto(`${baseUrl}/pr/42/?section=screenshots&view=changes&status=removed`);
  await local.waitForSelector('[data-testid="filter-toolbar"]');
  await local.locator('.entry-card .image-button').first().click();
  await expect(local.locator('[data-testid="lightbox"]')).toContainText(
    'Removed screenshot — only the baseline image is available.',
  );
  await expect(
    local.locator('[data-testid="lightbox"]').getByRole('button', { name: 'Current only' }),
  ).toBeDisabled();
  await local.keyboard.press('Escape');
  await expect(local.locator('[data-testid="lightbox"]')).toHaveCount(0);

  expect(errors).toEqual([]);
  await context.close();
});

test('keeps screenshot gallery and comparison viewer usable at mobile width', async () => {
  const context = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const local = await context.newPage();
  await local.goto(`${baseUrl}/pr/42/?section=screenshots&view=changes`);
  await local.waitForSelector('[data-testid="filter-toolbar"]');
  await expect(local.locator('.entry-card')).toHaveCount(5);
  const overflow = await local.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(1);
  const changed = local.locator('.entry-card[data-status="changed"]').first();
  const image = changed.locator('.compare-figure img').first();
  await expect
    .poll(() => image.evaluate((node) => (node as HTMLImageElement).naturalWidth))
    .toBeGreaterThan(0);
  const metrics = await image.evaluate((node) => {
    const img = node as HTMLImageElement;
    const rect = img.getBoundingClientRect();
    return { width: rect.width, height: rect.height, naturalWidth: img.naturalWidth, naturalHeight: img.naturalHeight };
  });
  expect(metrics.width).toBeLessThanOrEqual(390);
  expect(
    Math.abs(
      metrics.width / metrics.height - metrics.naturalWidth / metrics.naturalHeight,
    ),
  ).toBeLessThan(0.05);

  await changed.locator('.inspect-button').click();
  await local.waitForSelector('[data-testid="lightbox"]');
  const dialog = local.locator('[data-testid="lightbox"]');
  const stageBox = await dialog.locator('.viewer-stage').boundingBox();
  expect(stageBox?.height ?? 0).toBeGreaterThan(220);
  await expect(dialog.locator('.viewer-figure figcaption')).toHaveText(['Baseline', 'Current']);
  const toolbarBox = await dialog.locator('.viewer-toolbar').first().boundingBox();
  expect(toolbarBox?.width ?? 0).toBeLessThanOrEqual(390);
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();
  await context.close();
});

test('shows screenshot loading and error states on the production viewer', async () => {
  const context = await browser.newContext();
  const local = await context.newPage();
  let releaseManifest!: () => void;
  const manifestGate = new Promise<void>((resolve) => {
    releaseManifest = resolve;
  });
  await local.route('**/manifest.json', async (route) => {
    const response = await route.fetch();
    await manifestGate;
    await route.fulfill({ response });
  });
  await local.goto(`${baseUrl}/pr/42/?section=screenshots`, { waitUntil: 'domcontentloaded' });
  await expect(local.getByText('Loading screenshot report…')).toBeVisible();
  releaseManifest();
  await local.waitForSelector('[data-testid="filter-toolbar"]');
  await local.unroute('**/manifest.json');

  await local.route('**/manifest.json', (route) =>
    route.fulfill({ status: 500, contentType: 'application/json', body: '{}' }),
  );
  await local.goto(`${baseUrl}/pr/44/?section=screenshots`);
  await expect(local.locator('.error-message')).toContainText(
    'Unable to load the screenshot report',
  );
  await local.unroute('**/manifest.json');
  await context.close();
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

interface RetentionAppSpec {
  app: string;
  baselineRun: number;
  baselineSha: string;
}

interface RetentionRunSpec {
  runId: number;
  attempt: number;
  sha: string;
  captureStatus: string;
  captureScope: string;
  complete: boolean;
  apps: RetentionAppSpec[];
  affected?: string[];
}

function buildRetentionRun(
  root: string,
  name: string,
  spec: RetentionRunSpec,
  previousSite: string,
): string {
  const work = join(root, `retention-${name}`);
  const currentDir = join(work, 'current');
  const baselineDir = join(work, 'baseline');
  const diffDir = join(work, 'diff');
  const resultsPath = join(diffDir, 'results.json');
  const metadataPath = join(work, 'metadata.json');
  const reportDir = join(work, 'report');
  mkdirSync(work, { recursive: true });
  const baselinePng = makePng(640, 480);
  const currentPng = makePng(800, 600);
  for (const entry of spec.apps) {
    mkdirSync(join(currentDir, entry.app, 'desktop'), { recursive: true });
    mkdirSync(join(baselineDir, entry.app, 'desktop'), { recursive: true });
    writeFileSync(join(currentDir, entry.app, 'desktop', 'ready.png'), currentPng);
    writeFileSync(join(baselineDir, entry.app, 'desktop', 'ready.png'), baselinePng);
  }
  const runUrl = `https://github.com/example-org/example-app/actions/runs/${spec.runId}`;
  if (spec.apps.length > 0) {
    run('go', [
      'run', './cmd/ci-report', 'compare',
      '--current', currentDir,
      '--baseline', baselineDir,
      '--output', diffDir,
      '--results', resultsPath,
      '--baseline-label', 'retention baseline',
    ]);
  }
  const current = {
    runId: spec.runId,
    attempt: spec.attempt,
    runUrl,
    commit: spec.sha,
    branch: 'main',
    capturedAt: `2026-12-28T10:${String(spec.runId % 60).padStart(2, '0')}:00Z`,
    status: spec.captureStatus,
    scope: spec.captureScope,
  };
  const baselines = spec.apps.map((entry) => ({
    app: entry.app,
    status: 'available',
    label: `ci.yml run #${entry.baselineRun}`,
    reason: 'available',
    workflow: 'ci.yml',
    artifactName: 'shots',
    artifactId: entry.baselineRun,
    run: {
      runId: entry.baselineRun,
      attempt: 1,
      runUrl: `https://github.com/example-org/example-app/actions/runs/${entry.baselineRun}`,
      commit: entry.baselineSha,
      branch: 'main',
      capturedAt: '2026-12-27T10:00:00Z',
      status: 'succeeded',
      scope: spec.captureScope,
    },
  }));
  const baseline =
    baselines.length === 1
      ? {
          label: baselines[0].label,
          workflow: 'ci.yml',
          artifactName: 'shots',
          artifactId: baselines[0].artifactId,
          run: baselines[0].run,
        }
      : {
          label: 'per-project baselines',
          reason: 'mixed-baselines',
          projects: baselines,
        };
  writeFileSync(
    metadataPath,
    JSON.stringify(
      {
        baseline: spec.apps.length === 0
          ? { label: 'unavailable (visual capture not run)', reason: 'no-prior-baseline' }
          : baseline,
        current,
        capture: {
          status: spec.captureStatus,
          scope: spec.captureScope,
          complete: spec.complete,
        },
        comparison: {
          status: spec.apps.length > 0 ? 'compared' : 'not-run',
          complete: spec.complete,
        },
        projects: spec.apps.map((entry, index) => ({
          app: entry.app,
          capture: {
            status: spec.captureStatus,
            scope: spec.captureScope,
            complete: spec.complete,
            run: current,
          },
          evidence: { run: current, refreshed: 'captured' },
          baseline: {
            label: baselines[index].label,
            workflow: baselines[index].workflow,
            artifactName: baselines[index].artifactName,
            artifactId: baselines[index].artifactId,
            run: baselines[index].run,
          },
        })),
      },
      null,
      2,
    ),
  );
  const buildArgs = [
    'run', './cmd/ci-report', 'build',
    '--current', currentDir,
    '--app-dir', join(repoRoot, 'web', 'dist', 'browser'),
    '--output', reportDir,
    '--metadata', metadataPath,
  ];
  if (spec.apps.length > 0) {
    buildArgs.push('--results', resultsPath, '--diff-dir', diffDir);
  }
  run('go', buildArgs);

  const dashboard = JSON.parse(
    readFileSync(join(repoRoot, 'examples', 'consumer-repo', '.github', 'ci-report', 'dashboard.json'), 'utf8'),
  );
  dashboard.generatedAt = `2026-12-28T10:${String(spec.runId % 60).padStart(2, '0')}:30Z`;
  dashboard.run.id = spec.runId;
  dashboard.run.attempt = spec.attempt;
  dashboard.run.url = runUrl;
  dashboard.candidate.sha = spec.sha;
  dashboard.candidate.ref = 'main';
  dashboard.candidate.pullRequest = null;
  dashboard.visual.status = spec.captureStatus;
  dashboard.visual.scope = spec.captureScope;
  dashboard.visual.capture = {
    status: spec.captureStatus,
    scope: spec.captureScope,
    complete: spec.complete,
  };
  dashboard.visual.baseline = spec.apps.length > 0
    ? {
        status: 'valid',
        label: spec.apps.length === 1 ? `ci.yml run #${spec.apps[0].baselineRun}` : 'per-project baselines',
        reason: null,
        provenance: null,
      }
    : {
        status: 'unavailable',
        label: 'unavailable (visual capture not run)',
        reason: 'no-prior-baseline',
        provenance: null,
      };
  dashboard.visual.comparison = spec.apps.length > 0
    ? {
        status: 'compared',
        complete: spec.complete,
        comparable: true,
        reason: null,
        counts: { changed: spec.apps.length, new: 0, removed: 0, unchanged: 0 },
      }
    : {
        status: 'not-run',
        complete: false,
        comparable: false,
        reason: 'screenshot capture was skipped',
        counts: null,
      };
  dashboard.visual.counts = spec.apps.length > 0
    ? { changed: spec.apps.length, new: 0, removed: 0, unchanged: 0 }
    : null;
  if (spec.affected) {
    dashboard.scope.mode = 'affected';
    for (const side of ['incremental', 'cumulative']) {
      dashboard.scope[side].affectedProjects = spec.affected;
      dashboard.scope[side].affectedProjectCount = spec.affected.length;
      dashboard.scope[side].affectedProjectsKnown = true;
    }
  } else {
    dashboard.scope.mode = 'full';
    for (const side of ['incremental', 'cumulative']) {
      dashboard.scope[side].affectedProjects = [];
      dashboard.scope[side].affectedProjectCount = null;
      dashboard.scope[side].affectedProjectsKnown = false;
    }
  }
  writeFileSync(join(reportDir, 'dashboard.json'), JSON.stringify(dashboard, null, 2));

  const site = join(work, 'site');
  const assembleArgs = [
    'run', './cmd/ci-report', 'assemble',
    '--report', reportDir,
    '--output', site,
    '--kind', 'nightly',
    '--run-url', runUrl,
    '--updated-at', `2026-12-28T10:${String(spec.runId % 60).padStart(2, '0')}:45Z`,
    '--retain-visual',
    '--max-retained-projects', '50',
    '--max-retained-age-days', '30',
  ];
  if (previousSite) {
    assembleArgs.push('--site', previousSite);
  }
  run('go', assembleArgs);
  return site;
}

test('retains per-project visual evidence A/B/C/D/E while publishing latest dashboard and provenance', async () => {
  const root = join(tempRoot, 'retention-sequence');
  const sha = (char: string) => char.repeat(40);
  const siteA = buildRetentionRun(root, 'a', {
    runId: 100,
    attempt: 1,
    sha: sha('a'),
    captureStatus: 'succeeded',
    captureScope: 'affected',
    complete: true,
    apps: [{ app: 'alpha', baselineRun: 80, baselineSha: sha('8') }],
    affected: ['alpha'],
  }, '');
  const siteB = buildRetentionRun(root, 'b', {
    runId: 101,
    attempt: 1,
    sha: sha('b'),
    captureStatus: 'succeeded',
    captureScope: 'affected',
    complete: true,
    apps: [{ app: 'beta', baselineRun: 81, baselineSha: sha('9') }],
    affected: ['beta'],
  }, siteA);
  const siteC = buildRetentionRun(root, 'c', {
    runId: 102,
    attempt: 1,
    sha: sha('c'),
    captureStatus: 'not-run',
    captureScope: 'unknown',
    complete: false,
    apps: [],
  }, siteB);
  const siteD = buildRetentionRun(root, 'd', {
    runId: 103,
    attempt: 1,
    sha: sha('d'),
    captureStatus: 'succeeded',
    captureScope: 'affected',
    complete: true,
    apps: [{ app: 'alpha', baselineRun: 82, baselineSha: sha('7') }],
    affected: ['alpha'],
  }, siteC);
  // Run E lists alpha as affected but omits its capture while capturing gamma.
  // alpha must be partial/affected-project-not-captured, not not-affected; beta
  // remains unaffected. Both retain their prior evidence.
  const siteE = buildRetentionRun(root, 'e', {
    runId: 104,
    attempt: 1,
    sha: sha('e'),
    captureStatus: 'succeeded',
    captureScope: 'affected',
    complete: true,
    apps: [{ app: 'gamma', baselineRun: 83, baselineSha: sha('6') }],
    affected: ['alpha', 'gamma'],
  }, siteD);
  cpSync(siteC, join(siteDir, 'retention-c'), { recursive: true });
  cpSync(siteD, join(siteDir, 'retention-d'), { recursive: true });
  cpSync(siteE, join(siteDir, 'retention-e'), { recursive: true });

  const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  const local = await context.newPage();
  const errors: string[] = [];
  local.on('pageerror', (error) => errors.push(error.message));

  // Run C skipped E2E entirely: dashboard is latest C while both projects retain evidence.
  await local.goto(`${baseUrl}/retention-c/nightly/`);
  await local.waitForSelector('#dashboard-overview-title');
  await expect(local.locator('body')).toContainText('ci #102');
  await expect(local.locator('[data-testid="summary-visual"]')).toContainText('Not run');
  await local.locator('[data-testid="nav-screenshots"]').click();
  await local.waitForSelector('[data-testid="project-evidence"]');
  const cardsC = local.locator('[data-testid="project-card"]');
  await expect(cardsC).toHaveCount(2);
  const alphaC = local.locator('[data-testid="project-card"][data-project="alpha"]');
  const betaC = local.locator('[data-testid="project-card"][data-project="beta"]');
  await expect(alphaC).toContainText('Retained evidence');
  await expect(alphaC).toContainText('Not run');
  await expect(alphaC).toContainText('run #100');
  await expect(alphaC).toContainText('attempt 1');
  await expect(alphaC).toContainText('ci.yml run #80');
  await expect(betaC).toContainText('Retained evidence');
  await expect(betaC).toContainText('run #101');
  await expect(betaC).toContainText('ci.yml run #81');
  await expect(local.locator('[data-testid="group-retained"]')).toHaveCount(2);
  await expect(local.locator('[data-testid="group-capture-status"]').first()).toContainText(
    'Not run',
  );
  await expect(local.locator('[data-testid="entry-retained"]')).toHaveCount(2);
  const retainedImages = local.locator('.entry-card .compare-figure img');
  await expect(retainedImages).toHaveCount(6);
  await expect
    .poll(() =>
      retainedImages.first().evaluate((image) => (image as HTMLImageElement).naturalWidth),
    )
    .toBeGreaterThan(0);
  await local.locator('.entry-card .inspect-button').first().click();
  await local.waitForSelector('[data-testid="lightbox"]');
  const dialog = local.locator('[data-testid="lightbox"]');
  await expect(dialog.locator('[data-testid="viewer-project-evidence"]')).toContainText(
    'Retained visual evidence',
  );
  await expect(dialog.locator('[data-testid="viewer-project-evidence"]')).toContainText('run #100');
  await expect(dialog.locator('[data-testid="viewer-project-baseline"]')).toContainText(
    'ci.yml run #80',
  );
  await dialog.getByRole('button', { name: 'Overlay slider' }).click();
  await expect(dialog.locator('[data-testid="overlay-controls"]')).toBeVisible();
  await dialog.getByRole('button', { name: 'Pixel diff' }).click();
  await expect(dialog.locator('.viewer-figure figcaption')).toHaveText(['Pixel diff']);
  await dialog.getByRole('button', { name: 'Baseline only' }).click();
  await expect(dialog.locator('.viewer-figure figcaption')).toHaveText(['Baseline']);
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();

  // Run D captured alpha again (current evidence/baseline) while beta remains retained.
  await local.goto(`${baseUrl}/retention-d/nightly/`);
  await local.waitForSelector('#dashboard-overview-title');
  await expect(local.locator('body')).toContainText('ci #103');
  await local.locator('[data-testid="nav-quality"]').click();
  await local.waitForSelector('#dashboard-quality-title');
  await expect(local.locator('[data-testid="visual-retention"]')).toContainText(
    'Retained visual evidence applied',
  );
  const alphaRow = local.locator('[data-testid="visual-projects"] tr[data-project="alpha"]');
  const betaRow = local.locator('[data-testid="visual-projects"] tr[data-project="beta"]');
  await expect(alphaRow).toContainText('succeeded');
  await expect(alphaRow).toContainText('Captured in this run');
  await expect(alphaRow).toContainText('run #103');
  await expect(alphaRow).toContainText('ci.yml run #82');
  await expect(betaRow).toContainText('Not affected');
  await expect(betaRow).toContainText('Retained evidence');
  await expect(betaRow).toContainText('run #101');
  await expect(betaRow).toContainText('attempt 1');
  await expect(betaRow).toContainText('ci.yml run #81');
  await local.locator('[data-testid="nav-screenshots"]').click();
  await local.waitForSelector('[data-testid="project-card"]');
  const alphaD = local.locator('[data-testid="project-card"][data-project="alpha"]');
  const betaD = local.locator('[data-testid="project-card"][data-project="beta"]');
  await expect(alphaD).toContainText('Captured in this run');
  await expect(alphaD).toContainText('run #103');
  await expect(alphaD).toContainText('ci.yml run #82');
  await expect(betaD).toContainText('Retained evidence');
  await expect(betaD).toContainText('Not affected');
  await expect(betaD).toContainText('run #101');
  await expect(betaD).toContainText('ci.yml run #81');
  const alphaCard = local
    .locator('.report-group')
    .filter({ has: local.locator('.group-toggle', { hasText: 'alpha' }) })
    .locator('.entry-card')
    .first();
  await expect(alphaCard.locator('[data-testid="entry-provenance"]')).toContainText('Current run');
  await expect(alphaCard.locator('[data-testid="entry-provenance"]')).toContainText('run #103');
  const betaCard = local
    .locator('.report-group')
    .filter({ has: local.locator('.group-toggle', { hasText: 'beta' }) })
    .locator('.entry-card')
    .first();
  await expect(betaCard.locator('[data-testid="entry-retained"]')).toContainText('Retained');
  await expect(betaCard.locator('[data-testid="entry-provenance"]')).toContainText('run #101');
  await expect(betaCard.locator('[data-testid="entry-provenance"]')).not.toContainText('run #103');
  const imagesD = local.locator('.entry-card .compare-figure img');
  await expect(imagesD).toHaveCount(6);
  await expect
    .poll(() => imagesD.first().evaluate((image) => (image as HTMLImageElement).naturalWidth))
    .toBeGreaterThan(0);

  // Run E distinguishes affected-but-missing alpha from unaffected beta while
  // retaining both prior evidence sets and publishing gamma's current capture.
  await local.goto(`${baseUrl}/retention-e/nightly/`);
  await local.waitForSelector('#dashboard-overview-title');
  await expect(local.locator('body')).toContainText('ci #104');
  await local.locator('[data-testid="nav-quality"]').click();
  await local.waitForSelector('#dashboard-quality-title');
  const alphaRowE = local.locator('[data-testid="visual-projects"] tr[data-project="alpha"]');
  const betaRowE = local.locator('[data-testid="visual-projects"] tr[data-project="beta"]');
  const gammaRowE = local.locator('[data-testid="visual-projects"] tr[data-project="gamma"]');
  await expect(alphaRowE).toContainText('partial');
  await expect(alphaRowE).toContainText('affected-project-not-captured');
  await expect(alphaRowE).toContainText('Retained evidence');
  await expect(alphaRowE).toContainText('run #103');
  await expect(alphaRowE).toContainText('ci.yml run #82');
  await expect(betaRowE).toContainText('Not affected');
  await expect(betaRowE).toContainText('Retained evidence');
  await expect(betaRowE).toContainText('run #101');
  await expect(gammaRowE).toContainText('succeeded');
  await expect(gammaRowE).toContainText('Captured in this run');
  await expect(gammaRowE).toContainText('run #104');
  await local.locator('[data-testid="nav-screenshots"]').click();
  await local.waitForSelector('[data-testid="project-card"]');
  const alphaE = local.locator('[data-testid="project-card"][data-project="alpha"]');
  const betaE = local.locator('[data-testid="project-card"][data-project="beta"]');
  const gammaE = local.locator('[data-testid="project-card"][data-project="gamma"]');
  await expect(alphaE).toContainText('Retained evidence');
  await expect(alphaE).toContainText('Partial');
  await expect(alphaE).toContainText('run #103');
  await expect(betaE).toContainText('Retained evidence');
  await expect(betaE).toContainText('Not affected');
  await expect(betaE).toContainText('run #101');
  await expect(gammaE).toContainText('Captured in this run');
  await expect(gammaE).toContainText('run #104');
  expect(errors).toEqual([]);
  await context.close();
});

interface ComparedProjectSpec {
  app: string;
  baselineStatus: 'available' | 'awaiting-baseline' | 'unavailable';
  baselineReason: string;
  baselineRun?: number;
}

interface ComparedRunSpec {
  runId: number;
  attempt: number;
  sha: string;
  captureStatus: string;
  captureScope: string;
  complete: boolean;
  projects: ComparedProjectSpec[];
  baselineStatus: string;
  baselineReason: string;
  captureResult: string;
  compareResult: string;
  currentApps: string[];
  baselineApps: string[];
}

function buildComparedRun(
  root: string,
  name: string,
  spec: ComparedRunSpec,
  previousSite: string,
  kind: 'pr' | 'nightly' = 'nightly',
): string {
  const work = join(root, `compared-${name}`);
  const currentDir = join(work, 'current');
  const baselineDir = join(work, 'baseline');
  const diffDir = join(work, 'diff');
  const resultsPath = join(diffDir, 'results.json');
  const selectionPath = join(work, 'baseline.json');
  const metadataPath = join(work, 'metadata.json');
  const evidenceDir = join(work, 'evidence');
  const visualEvidencePath = join(evidenceDir, 'visual-evidence.json');
  const reportDir = join(work, 'report');
  const configPath = join(work, 'config.json');
  const runUrl = `https://github.com/acme/widgets/actions/runs/${spec.runId}`;
  const png = makePng(640, 480);
  mkdirSync(work, { recursive: true });
  mkdirSync(currentDir, { recursive: true });
  mkdirSync(baselineDir, { recursive: true });
  mkdirSync(evidenceDir, { recursive: true });
  for (const app of spec.currentApps) {
    mkdirSync(join(currentDir, app, 'desktop'), { recursive: true });
    writeFileSync(join(currentDir, app, 'desktop', 'ready.png'), png);
  }
  for (const app of spec.baselineApps) {
    mkdirSync(join(baselineDir, app, 'desktop'), { recursive: true });
    writeFileSync(join(baselineDir, app, 'desktop', 'ready.png'), png);
  }
  const capturedAt = `2026-12-28T10:${String(spec.runId % 60).padStart(2, '0')}:00Z`;
  const selection: Record<string, unknown> = {
    status: spec.baselineStatus,
    label: spec.projects.length > 1 ? 'per-project baselines' : `ci.yml run #${spec.projects[0]?.baselineRun ?? 1}`,
    reason: spec.baselineReason,
    projects: spec.projects.map((project) => ({
      app: project.app,
      status: project.baselineStatus,
      label:
        project.baselineStatus === 'available'
          ? `ci.yml run #${project.baselineRun ?? 1}`
          : project.baselineStatus === 'awaiting-baseline'
            ? `none (no compatible baseline for ${project.app})`
            : `unavailable (baseline artifact for ${project.app})`,
      reason: project.baselineReason,
      ...(project.baselineStatus === 'available'
        ? {
            workflow: 'ci.yml',
            artifactName: 'screenshots',
            artifactId: (project.baselineRun ?? 1) * 10,
            run: {
              runId: project.baselineRun ?? 1,
              attempt: 1,
              runUrl: `https://github.com/acme/widgets/actions/runs/${project.baselineRun ?? 1}`,
              commit: spec.sha,
              branch: 'main',
              capturedAt,
              status: 'succeeded',
              scope: 'full',
            },
          }
        : {}),
    })),
  };
  writeFileSync(selectionPath, JSON.stringify(selection, null, 2));
  writeFileSync(
    configPath,
    JSON.stringify({ visual: { artifactName: 'screenshots', workflows: ['ci.yml'] } }, null, 2),
  );
  writeFileSync(
    join(evidenceDir, 'run.json'),
    JSON.stringify({
      id: spec.runId,
      run_attempt: spec.attempt,
      html_url: runUrl,
      event: 'push',
      name: 'ci',
      status: 'completed',
      conclusion: 'success',
      head_sha: spec.sha,
      head_branch: 'main',
      run_started_at: capturedAt,
      updated_at: capturedAt,
    }),
  );
  writeFileSync(
    join(evidenceDir, 'jobs.json'),
    JSON.stringify({
      jobs: [
        {
          id: 1,
          name: 'e2e',
          status: 'completed',
          conclusion: spec.captureResult === 'success' ? 'success' : 'skipped',
          started_at: capturedAt,
          completed_at: capturedAt,
        },
      ],
    }),
  );
  writeFileSync(
    join(evidenceDir, 'context.json'),
    JSON.stringify({
      repository: 'acme/widgets',
      event: 'push',
      ref: 'main',
      headSha: spec.sha,
      runId: spec.runId,
      attempt: spec.attempt,
      runUrl,
      conclusion: 'success',
    }),
  );

  if (spec.compareResult === 'success' || spec.compareResult === 'failure') {
    const available = spec.projects.filter((p) => p.baselineStatus === 'available').map((p) => p.app);
    const compareArgs = [
      'run', './cmd/ci-report', 'compare',
      '--current', currentDir,
      '--baseline', baselineDir,
      '--baseline-selection', selectionPath,
      '--output', diffDir,
      '--results', resultsPath,
      '--baseline-label', String(selection['label']),
    ];
    if (available.length > 0) compareArgs.push('--baseline-projects', available.join(','));
    run('go', compareArgs);
  }

  run('go', [
    'run', './cmd/ci-report', 'visual',
    '--baseline-selection', selectionPath,
    '--screenshots', currentDir,
    '--context', join(evidenceDir, 'context.json'),
    '--jobs', join(evidenceDir, 'jobs.json'),
    '--capture-result', spec.captureResult,
    '--compare-result', spec.compareResult,
    '--scope', spec.captureScope === 'affected' ? 'affected' : 'full',
    '--metadata-output', metadataPath,
    '--evidence-output', visualEvidencePath,
  ]);

  const buildArgs = [
    'run', './cmd/ci-report', 'build',
    '--current', currentDir,
    '--app-dir', join(repoRoot, 'web', 'dist', 'browser'),
    '--metadata', metadataPath,
    '--output', reportDir,
  ];
  if (spec.compareResult === 'success' || spec.compareResult === 'failure') {
    buildArgs.push('--results', resultsPath, '--diff-dir', diffDir);
  }
  run('go', buildArgs);

  run('go', [
    'run', './cmd/ci-report', 'dashboard',
    '--evidence', evidenceDir,
    '--manifest', join(reportDir, 'manifest.json'),
    '--config', configPath,
    '--output', join(reportDir, 'dashboard.json'),
    '--repository', 'acme/widgets',
    '--generated-at', capturedAt,
  ]);

  const site = join(work, 'site');
  if (kind === 'pr') {
    run('go', [
      'run', './cmd/ci-report', 'assemble',
      '--report', reportDir,
      '--output', site,
      '--kind', 'pr',
      '--pr-number', String(spec.runId),
      '--run-url', runUrl,
      '--updated-at', capturedAt,
    ]);
  } else {
    const assembleArgs = [
      'run', './cmd/ci-report', 'assemble',
      '--report', reportDir,
      '--output', site,
      '--kind', 'nightly',
      '--run-url', runUrl,
      '--updated-at', capturedAt,
      '--retain-visual',
      '--max-retained-projects', '50',
      '--max-retained-age-days', '30',
    ];
    if (previousSite) assembleArgs.push('--site', previousSite);
    run('go', assembleArgs);
  }
  return site;
}

test('distinguishes not-compared screenshots from unchanged and new through compare, assembly, retention and browser UI', async () => {
  const root = join(tempRoot, 'not-compared-sequence');
  const sha = (char: string) => char.repeat(40);
  const siteA = buildComparedRun(root, 'a', {
    runId: 200,
    attempt: 1,
    sha: sha('a'),
    captureStatus: 'succeeded',
    captureScope: 'full',
    complete: true,
    baselineStatus: 'available',
    baselineReason: 'available',
    captureResult: 'success',
    compareResult: 'success',
    currentApps: ['alpha'],
    baselineApps: ['alpha'],
    projects: [{ app: 'alpha', baselineStatus: 'available', baselineReason: 'available', baselineRun: 100 }],
  }, '');
  const siteB = buildComparedRun(root, 'b', {
    runId: 201,
    attempt: 1,
    sha: sha('b'),
    captureStatus: 'succeeded',
    captureScope: 'full',
    complete: true,
    baselineStatus: 'available',
    baselineReason: 'partial-compatible-baselines',
    captureResult: 'success',
    compareResult: 'success',
    currentApps: ['alpha', 'beta'],
    baselineApps: ['alpha'],
    projects: [
      { app: 'alpha', baselineStatus: 'available', baselineReason: 'available', baselineRun: 100 },
      { app: 'beta', baselineStatus: 'awaiting-baseline', baselineReason: 'no-prior-baseline' },
    ],
  }, siteA);
  const siteC = buildComparedRun(root, 'c', {
    runId: 202,
    attempt: 1,
    sha: sha('c'),
    captureStatus: 'not-run',
    captureScope: 'unknown',
    complete: false,
    baselineStatus: 'available',
    baselineReason: 'partial-compatible-baselines',
    captureResult: 'skipped',
    compareResult: 'skipped',
    currentApps: [],
    baselineApps: ['alpha'],
    projects: [
      { app: 'alpha', baselineStatus: 'available', baselineReason: 'available', baselineRun: 100 },
      { app: 'beta', baselineStatus: 'awaiting-baseline', baselineReason: 'no-prior-baseline' },
    ],
  }, siteB);
  const unavailableSite = buildComparedRun(root, 'unavailable', {
    runId: 48,
    attempt: 1,
    sha: sha('d'),
    captureStatus: 'succeeded',
    captureScope: 'full',
    complete: true,
    baselineStatus: 'awaiting-baseline',
    baselineReason: 'no-prior-baseline',
    captureResult: 'success',
    compareResult: 'success',
    currentApps: ['alpha', 'beta'],
    baselineApps: [],
    projects: [
      { app: 'alpha', baselineStatus: 'awaiting-baseline', baselineReason: 'no-prior-baseline' },
      { app: 'beta', baselineStatus: 'awaiting-baseline', baselineReason: 'no-prior-baseline' },
    ],
  }, '', 'pr');
  cpSync(siteB, join(siteDir, 'not-compared-b'), { recursive: true });
  cpSync(siteC, join(siteDir, 'not-compared-c'), { recursive: true });
  cpSync(unavailableSite, join(siteDir, 'not-compared-unavailable'), { recursive: true });

  const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  const local = await context.newPage();
  const errors: string[] = [];
  local.on('pageerror', (error) => errors.push(error.message));

  // Mixed baseline run: alpha is genuinely unchanged; beta is current-only not compared.
  await local.goto(`${baseUrl}/not-compared-b/nightly/`);
  await local.waitForSelector('#dashboard-overview-title');
  await expect(local.locator('[data-testid="summary-visual"]')).toContainText('0 changed · 0 new');
  await expect(local.locator('[data-testid="summary-visual"]')).toContainText('1 unchanged');
  await expect(local.locator('[data-testid="summary-visual"]')).toContainText('1 not compared');
  await local.locator('[data-testid="nav-quality"]').click();
  await local.waitForSelector('#dashboard-quality-title');
  await expect(local.locator('.visual-counts')).toContainText('1 unchanged');
  await expect(local.locator('.visual-counts')).toContainText('1 not compared');
  await local.locator('[data-testid="nav-screenshots"]').click();
  await local.waitForSelector('[data-testid="filter-toolbar"]');
  const betaCard = local
    .locator('.report-group')
    .filter({ has: local.locator('.group-toggle', { hasText: 'beta' }) })
    .locator('.entry-card')
    .first();
  await expect(betaCard).toHaveAttribute('data-status', 'not-compared');
  await expect(betaCard).toContainText('not compared');
  await expect(betaCard.locator('[data-testid="not-compared-reason"]')).toContainText(
    'awaiting-baseline',
  );
  await expect(betaCard.locator('.compare-figure')).toHaveCount(0);
  await expect
    .poll(() =>
      betaCard.locator('img').evaluate((image) => (image as HTMLImageElement).naturalWidth),
    )
    .toBeGreaterThan(0);
  await expect(local.locator('.entry-card[data-status="unchanged"]')).toHaveCount(1);
  await expect(local.locator('.entry-card[data-status="new"]')).toHaveCount(0);
  await local.goto(`${baseUrl}/not-compared-b/nightly/?section=screenshots&view=gallery&status=not-compared`);
  await local.waitForSelector('[data-testid="filter-toolbar"]');
  await expect(local.locator('.entry-card')).toHaveCount(1);
  await expect(local.locator('.entry-card')).toHaveAttribute('data-status', 'not-compared');
  await local.locator('.entry-card .image-button').click();
  await local.waitForSelector('[data-testid="lightbox"]');
  const dialog = local.locator('[data-testid="lightbox"]');
  await expect(dialog.locator('[data-testid="not-compared-note"]')).toContainText(
    'Not compared — baseline awaiting-baseline (no-prior-baseline)',
  );
  await expect(dialog.locator('.viewer-image')).toHaveAttribute('src', /current\/beta/);
  for (const label of ['Side by side', 'Overlay slider', 'Pixel diff', 'Baseline only']) {
    await expect(dialog.getByRole('button', { name: label, exact: true })).toBeDisabled();
  }
  await expect(dialog.getByRole('button', { name: 'Current only', exact: true })).toBeEnabled();
  await expect(dialog.locator('.viewer-downloads a')).toHaveCount(1);
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();

  // Skipped capture retains both projects, preserving beta's not-compared contract.
  await local.goto(`${baseUrl}/not-compared-c/nightly/`);
  await local.waitForSelector('#dashboard-overview-title');
  await expect(local.locator('[data-testid="summary-visual"]')).toContainText('Not run');
  await local.locator('[data-testid="nav-quality"]').click();
  await local.waitForSelector('#dashboard-quality-title');
  await expect(local.locator('.visual-counts')).toContainText('unavailable');
  await local.locator('[data-testid="nav-screenshots"]').click();
  await local.waitForSelector('[data-testid="project-evidence"]');
  await local.waitForSelector('[data-testid="project-card"]');
  await expect(local.locator('[data-testid="project-card"][data-project="beta"]')).toContainText(
    'Retained evidence',
  );
  const retainedBeta = local
    .locator('.report-group')
    .filter({ has: local.locator('.group-toggle', { hasText: 'beta' }) })
    .locator('.entry-card')
    .first();
  await expect(retainedBeta).toHaveAttribute('data-status', 'not-compared');
  await expect(retainedBeta.locator('[data-testid="entry-retained"]')).toHaveText('Retained');
  await expect(retainedBeta.locator('[data-testid="not-compared-reason"]')).toContainText(
    'awaiting-baseline',
  );
  await expect(retainedBeta.locator('.compare-figure')).toHaveCount(0);

  // All baselines unavailable: never presented as new or unchanged.
  await local.goto(`${baseUrl}/not-compared-unavailable/pr/48/`);
  await local.waitForSelector('#dashboard-overview-title');
  await local.locator('[data-testid="nav-screenshots"]').click();
  await local.waitForSelector('[data-testid="filter-toolbar"]');
  await expect(local.locator('[data-testid="header-summary"]').or(local.locator('.report-header'))).toContainText('Not compared');
  await expect(local.locator('.entry-card')).toHaveCount(2);
  await expect(local.locator('.entry-card[data-status="not-compared"]')).toHaveCount(2);
  await expect(local.locator('.entry-card[data-status="new"]')).toHaveCount(0);
  await expect(local.locator('.entry-card[data-status="unchanged"]')).toHaveCount(0);
  await local.locator('[data-testid="view-changes"]').click();
  await local.waitForSelector('.changes-summary');
  await expect(local.locator('.changes-summary')).toContainText('2 not compared');
  await expect(local.locator('.entry-card')).toHaveCount(0);
  await expect(local.locator('[data-testid="unchanged-toggle"]')).toContainText(
    'Show 2 not compared screenshots',
  );
  await local.locator('[data-testid="unchanged-toggle"]').click();
  await expect(local.locator('.entry-card[data-status="not-compared"]')).toHaveCount(2);
  expect(errors).toEqual([]);
  await context.close();
});

test('renders truthful partial reports with diagnostics for recoverable evidence failures', async () => {
  const root = join(tempRoot, 'partial-evidence');
  const evidenceDir = join(root, 'evidence');
  const reportDir = join(root, 'report');
  const site = join(root, 'site');
  const configPath = join(root, 'config.json');
  const runUrl = 'https://github.com/acme/widgets/actions/runs/800';
  mkdirSync(evidenceDir, { recursive: true });
  writeFileSync(
    join(evidenceDir, 'run.json'),
    JSON.stringify({
      id: 800,
      run_attempt: 2,
      html_url: runUrl,
      event: 'push',
      name: 'ci',
      status: 'completed',
      conclusion: 'failure',
      head_sha: 'f'.repeat(40),
      head_branch: 'main',
      run_started_at: '2026-12-28T10:00:00Z',
      updated_at: '2026-12-28T10:03:00Z',
    }),
  );
  writeFileSync(
    join(evidenceDir, 'jobs.json'),
    JSON.stringify({
      jobs: [
        {
          id: 1,
          name: 'build',
          status: 'completed',
          conclusion: 'failure',
          started_at: '2026-12-28T10:00:00Z',
          completed_at: '2026-12-28T10:01:00Z',
        },
        {
          id: 2,
          name: 'web',
          status: 'completed',
          conclusion: 'success',
          started_at: '2026-12-28T10:00:00Z',
          completed_at: '2026-12-28T10:01:30Z',
        },
        { id: 3, name: 'e2e', status: 'completed', conclusion: 'skipped' },
      ],
    }),
  );
  writeFileSync(join(evidenceDir, 'web-test.json'), '{not-json');
  writeFileSync(join(evidenceDir, 'lcov.info'), '{"not":"lcov"}\n');
  writeFileSync(
    configPath,
    JSON.stringify({
      tests: [
        {
          id: 'web-tests',
          label: 'Web tests',
          platform: 'node',
          job: 'web',
          adapter: 'vitest-json',
          path: 'web-test.json',
        },
      ],
      coverage: [
        { id: 'web', label: 'Web coverage', job: 'web', adapter: 'lcov', path: 'lcov.info' },
      ],
      visual: { job: 'e2e', artifactName: 'screenshots', workflows: ['ci.yml'] },
    }),
  );
  run('go', [
    'run', './cmd/ci-report', 'build',
    '--current', join(root, 'missing-current'),
    '--app-dir', join(repoRoot, 'web', 'dist', 'browser'),
    '--output', reportDir,
  ]);
  run('go', [
    'run', './cmd/ci-report', 'dashboard',
    '--evidence', evidenceDir,
    '--manifest', join(reportDir, 'manifest.json'),
    '--config', configPath,
    '--output', join(reportDir, 'dashboard.json'),
    '--repository', 'acme/widgets',
    '--generated-at', '2026-12-28T10:04:00Z',
  ]);
  run('go', [
    'run', './cmd/ci-report', 'assemble',
    '--report', reportDir,
    '--output', site,
    '--kind', 'pr',
    '--pr-number', '49',
    '--run-url', runUrl,
    '--updated-at', '2026-12-28T10:04:00Z',
  ]);
  cpSync(site, join(siteDir, 'partial-report'), { recursive: true });

  const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  const local = await context.newPage();
  const errors: string[] = [];
  local.on('pageerror', (error) => errors.push(error.message));
  await local.goto(`${baseUrl}/partial-report/pr/49/`);
  await local.waitForSelector('#dashboard-overview-title');
  await expect(local.locator('#dashboard-overview-title')).toContainText('failure');
  await expect(local.locator('[data-testid="summary-reporting"]')).toContainText('partial');
  await expect(local.locator('[data-testid="summary-gate"]')).toContainText('failure');
  await expect(local.locator('body')).toContainText('attempt 2');
  await expect(local.locator('body')).toContainText('Reporting attention');
  await expect(local.locator('body')).toContainText('invalid-web-tests-test-results');
  await expect(local.locator('body')).toContainText('invalid-web-coverage');
  await expect(local.locator('body')).toContainText('visual-baseline-awaiting');
  await expect(local.locator('body')).toContainText('visual-capture-unknown');
  await expect(local.locator('body')).toContainText('visual-comparison-unknown');
  await local.locator('[data-testid="nav-quality"]').click();
  await local.waitForSelector('#dashboard-quality-title');
  const quality = local.locator('body');
  await expect(quality).toContainText('Web tests');
  await expect(quality).toContainText('unavailable');
  await expect(quality).toContainText('Totals unavailable for this group');
  await local.locator('[data-testid="nav-screenshots"]').click();
  await local.waitForSelector('.state-message');
  await expect(local.locator('.state-message')).toContainText('No screenshots in this report');
  expect(errors).toEqual([]);
  await context.close();
});
