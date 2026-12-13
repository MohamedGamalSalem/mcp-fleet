import fs from 'node:fs';
import path from 'node:path';
import readline from 'node:readline';
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);

const MAX_SNAPSHOT_BYTES = 64 * 1024;
const MAX_META_BYTES = 4 * 1024;
const proxyServer = process.env.FLEET_BROWSER_PROXY || '';
const proxyUser = process.env.FLEET_BROWSER_PROXY_USER || '';
const proxyPass = process.env.FLEET_BROWSER_PROXY_PASS || '';
const maxImageBytes = Number.parseInt(process.env.FLEET_BROWSER_MAX_IMAGE || '1572864', 10) || (1536 * 1024);

let allowedOrigins = new Set();
try {
  const parsed = JSON.parse(process.env.FLEET_BROWSER_ORIGINS || '[]');
  if (Array.isArray(parsed)) {
    allowedOrigins = new Set(parsed);
  }
} catch (err) {
  process.stderr.write(`invalid FLEET_BROWSER_ORIGINS: ${err?.message || err}\n`);
}

let browser = null;
let context = null;
let mainPage = null;

function isAllowedURL(rawURL) {
  if (!rawURL) return false;
  let u;
  try {
    u = new URL(rawURL);
  } catch {
    return false;
  }
  if (u.protocol !== 'http:' && u.protocol !== 'https:') {
    return false;
  }
  if (u.username || u.password) {
    return false;
  }
  return allowedOrigins.has(u.origin);
}

function loadPlaywright() {
  const candidates = [];
  const envPath = (process.env.FLEET_PLAYWRIGHT_PATH || '').trim();
  if (envPath) {
    candidates.push(envPath);
    candidates.push(path.join(envPath, 'playwright'));
    candidates.push(path.join(envPath, 'playwright-core'));
  }

  // Standard Node resolution before probing global npm paths.
  candidates.push('playwright', 'playwright-core');

  const searchDirs = [path.join(process.cwd(), 'node_modules')];
  if (process.env.NODE_PATH) {
    for (const dir of process.env.NODE_PATH.split(path.delimiter)) {
      if (dir) searchDirs.push(dir);
    }
  }
  if (process.env.FLEET_NPM_ROOT) {
    searchDirs.push(process.env.FLEET_NPM_ROOT);
  }
  if (process.platform === 'win32') {
    if (process.env.APPDATA) {
      searchDirs.push(path.join(process.env.APPDATA, 'npm', 'node_modules'));
    }
  } else {
    searchDirs.push(
      '/opt/homebrew/lib/node_modules',
      '/usr/local/lib/node_modules',
      '/usr/lib/node_modules',
    );
  }

  const subpaths = [
    'playwright',
    'playwright-core',
    path.join('@playwright', 'cli', 'node_modules', 'playwright'),
    path.join('@playwright', 'cli', 'node_modules', 'playwright-core'),
  ];
  for (const dir of searchDirs) {
    for (const sub of subpaths) {
      candidates.push(path.join(dir, sub));
    }
  }

  for (const candidate of candidates) {
    if (path.isAbsolute(candidate) && !fs.existsSync(candidate)) {
      continue;
    }
    try {
      const mod = require(candidate);
      if (mod && mod.chromium) {
        return mod;
      }
    } catch {
      // Try next candidate.
    }
  }

  throw new Error('playwright is not installed (run: npm install -g playwright && npx playwright install chromium)');
}

async function ensurePage() {
  if (mainPage && !mainPage.isClosed()) {
    return mainPage;
  }
  await closeBrowser();

  if (!proxyServer || !proxyUser || !proxyPass || allowedOrigins.size === 0) {
    throw new Error('browser worker missing required proxy or origin configuration');
  }

  const pw = loadPlaywright();
  const launchOpts = {
    headless: true,
    args: [
      '--force-webrtc-ip-handling-policy=disable_non_proxied_udp',
      '--enforce-webrtc-ip-permission-check',
      '--disable-quic',
      '--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE 127.0.0.1',
    ],
    proxy: {
      server: proxyServer,
      username: proxyUser,
      password: proxyPass,
      // Force Chromium to route localhost/127.0.0.1 through the allow-list proxy too.
      bypass: '<-loopback>',
    },
  };
  browser = await pw.chromium.launch(launchOpts);
  browser.on('disconnected', () => {
    browser = null;
    context = null;
    mainPage = null;
  });

  context = await browser.newContext({
    serviceWorkers: 'block',
    acceptDownloads: false,
    permissions: [],
    viewport: { width: 1280, height: 800 },
  });

  mainPage = await context.newPage();

  context.on('page', (p) => {
    if (p !== mainPage) {
      p.close().catch(() => {});
    }
  });
  mainPage.on('dialog', (d) => {
    d.dismiss().catch(() => {});
  });

  await context.route('**/*', (route) => {
    const reqURL = route.request().url();
    if (reqURL === 'about:blank') {
      return route.continue().catch(() => {});
    }
    if (!isAllowedURL(reqURL)) {
      return route.abort('blockedbyclient').catch(() => {});
    }
    return route.continue().catch(() => {});
  });

  return mainPage;
}

async function closeBrowser() {
  const c = context;
  const b = browser;
  mainPage = null;
  context = null;
  browser = null;
  if (c) {
    await c.close().catch(() => {});
  }
  if (b) {
    await b.close().catch(() => {});
  }
}

async function enforceCurrentOrigin(page) {
  const cur = page.url();
  if (!cur || cur === 'about:blank') {
    return;
  }
  if (!isAllowedURL(cur)) {
    await page.goto('about:blank', { waitUntil: 'load', timeout: 5000 }).catch(() => {});
    throw new Error('navigation blocked: origin not allowed');
  }
}

async function pageInfoJSON(page) {
  const title = truncateUTF8(String(await page.title().catch(() => '')), MAX_META_BYTES);
  const url = truncateUTF8(String(page.url() || ''), MAX_META_BYTES);
  return JSON.stringify({ url, title });
}

function truncateUTF8(str, maxBytes) {
  const buf = Buffer.from(str, 'utf8');
  if (buf.length <= maxBytes) {
    return str;
  }
  let end = maxBytes;
  while (end > 0 && (buf[end] & 0xc0) === 0x80) {
    end--;
  }
  return buf.subarray(0, end).toString('utf8') + '\n...[truncated]';
}

function scrubSecret(msg, secret) {
  if (!secret || !msg) return String(msg || '');
  let out = String(msg).split(secret).join('[REDACTED]');
  const escaped = JSON.stringify(secret).slice(1, -1);
  if (escaped && escaped !== secret) {
    out = out.split(escaped).join('[REDACTED]');
  }
  return out;
}

async function handleRequest(req) {
  const action = req.action;
  if (action === 'close') {
    await closeBrowser();
    return { ok: true, content: 'browser closed', exit: true };
  }

  const page = await ensurePage();

  switch (action) {
    case 'goto': {
      if (!isAllowedURL(req.url)) {
        throw new Error('origin not allowed');
      }
      try {
        await page.goto(req.url, { waitUntil: 'domcontentloaded', timeout: 30000 });
      } catch (err) {
        await enforceCurrentOrigin(page).catch(() => {});
        throw err;
      }
      await enforceCurrentOrigin(page);
      return { ok: true, content: await pageInfoJSON(page) };
    }
    case 'snapshot': {
      await enforceCurrentOrigin(page);
      let snap = '';
      const body = page.locator('body');
      if (typeof body.ariaSnapshot === 'function') {
        try {
          snap = await body.ariaSnapshot({ timeout: 15000 });
        } catch {
          snap = await body.innerText({ timeout: 15000 });
        }
      } else {
        snap = await body.innerText({ timeout: 15000 });
      }
      const title = truncateUTF8(String(await page.title().catch(() => '')), MAX_META_BYTES);
      const url = truncateUTF8(String(page.url() || ''), MAX_META_BYTES);
      return {
        ok: true,
        content: JSON.stringify({
          url,
          title,
          snapshot: truncateUTF8(String(snap || ''), MAX_SNAPSHOT_BYTES),
        }),
      };
    }
    case 'screenshot': {
      await enforceCurrentOrigin(page);
      const opts = { type: 'jpeg', quality: 80, fullPage: !!req.full_page };
      let buf = await page.screenshot(opts);
      if (buf.length > maxImageBytes) {
        buf = await page.screenshot({ type: 'jpeg', quality: 60, fullPage: !!req.full_page });
      }
      if (buf.length > maxImageBytes) {
        throw new Error(`screenshot exceeds ${maxImageBytes} bytes (${buf.length} bytes)`);
      }
      return {
        ok: true,
        content: await pageInfoJSON(page),
        image_base64: buf.toString('base64'),
        image_mime: 'image/jpeg',
      };
    }
    case 'click': {
      await enforceCurrentOrigin(page);
      await page.locator(req.selector).first().click({ timeout: 15000 });
      await enforceCurrentOrigin(page);
      return { ok: true, content: await pageInfoJSON(page) };
    }
    case 'fill': {
      await enforceCurrentOrigin(page);
      const value = req.text ?? '';
      try {
        await page.locator(req.selector).first().fill(value, { timeout: 15000 });
      } catch (err) {
        throw new Error(scrubSecret(err?.message || String(err), value));
      }
      await enforceCurrentOrigin(page);
      return { ok: true, content: await pageInfoJSON(page) };
    }
    case 'press': {
      await enforceCurrentOrigin(page);
      await page.keyboard.press(req.key);
      await enforceCurrentOrigin(page);
      return { ok: true, content: await pageInfoJSON(page) };
    }
    case 'back': {
      await page.goBack({ waitUntil: 'domcontentloaded', timeout: 15000 });
      await enforceCurrentOrigin(page);
      return { ok: true, content: await pageInfoJSON(page) };
    }
    case 'reload': {
      await enforceCurrentOrigin(page);
      await page.reload({ waitUntil: 'domcontentloaded', timeout: 15000 });
      await enforceCurrentOrigin(page);
      return { ok: true, content: await pageInfoJSON(page) };
    }
    default:
      throw new Error(`unknown browser action: ${action}`);
  }
}

function sendResponse(resp) {
  process.stdout.write(JSON.stringify(resp) + '\n');
}

const rl = readline.createInterface({
  input: process.stdin,
  crlfDelay: Infinity,
});

let shuttingDown = false;
async function shutdown(code) {
  if (shuttingDown) return;
  shuttingDown = true;
  rl.close();
  await closeBrowser();
  process.exit(code);
}

process.on('SIGINT', () => { shutdown(0); });
process.on('SIGTERM', () => { shutdown(0); });
process.on('uncaughtException', (err) => {
  process.stderr.write(`uncaughtException: ${err?.stack || err}\n`);
  shutdown(1);
});
process.on('unhandledRejection', (err) => {
  process.stderr.write(`unhandledRejection: ${err?.stack || err}\n`);
  shutdown(1);
});

(async () => {
  try {
    for await (const line of rl) {
      const trimmed = line.trim();
      if (!trimmed) continue;
      let req;
      try {
        req = JSON.parse(trimmed);
      } catch (err) {
        sendResponse({ id: '', ok: false, error: `invalid request JSON: ${err?.message || err}` });
        continue;
      }
      const id = String(req.id ?? '');
      try {
        const res = await handleRequest(req);
        const shouldExit = !!res.exit;
        delete res.exit;
        sendResponse({ id, ...res });
        if (shouldExit) {
          await shutdown(0);
          return;
        }
      } catch (err) {
        const msg = err?.message ? String(err.message) : String(err);
        sendResponse({ id, ok: false, error: msg });
      }
    }
  } finally {
    await closeBrowser();
  }
})();
