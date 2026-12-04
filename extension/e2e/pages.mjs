// Drives the extension's pages with Playwright's Chromium (playwright-core,
// nothing downloaded) against a THROWAWAY san_acceptance server holding the
// demo project (see README "Test builds and dev servers" for how it is
// seeded). Never point it at the real server on 7485.
//
//   node e2e/pages.mjs [--server URL] http://127.0.0.1:17490 <screenshot dir>
//       the pages from `vite preview` (the server must be started with
//       --dev-origin http://127.0.0.1:17490)
//   node e2e/pages.mjs [--server URL] --extension <unpacked test build> <screenshot dir>
//       the test build loaded as an unpacked extension (its
//       VITE_DEFAULT_SERVER must be the throwaway server)
//
// --server is that throwaway server (default http://127.0.0.1:17488): the
// checks call it directly to start a run. The script also serves a stand-in
// "app under test" on 127.0.0.1:17489 (APP_PORT), which the demo project's
// urls must match (http://127.0.0.1:17489/*).
//
// It prints one line per check and exits non-zero on the first failure or
// on any console error.

import { mkdirSync, mkdtempSync, rmSync } from 'node:fs';
import http from 'node:http';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { chromium } from 'playwright-core';

const args = process.argv.slice(2);
let server = 'http://127.0.0.1:17488';
const si = args.indexOf('--server');
if (si >= 0) {
  server = args[si + 1];
  args.splice(si, 2);
}
const asExtension = args[0] === '--extension';
if (asExtension) args.shift();
const [target, shots] = args;
if (!target || !shots) {
  console.error('usage: node e2e/pages.mjs [--server URL] [--extension <dist>|<base url>] <screenshot dir>');
  process.exit(2);
}
mkdirSync(shots, { recursive: true });

// The stand-in app under test (loopback only).
const appPort = Number(process.env.APP_PORT || 17489);
const appServer = http.createServer((req, res) => {
  res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
  res.end(`<!doctype html><title>Demo Shop</title><body style="margin:0;font:15px Segoe UI,sans-serif;background:#f4f4f5">
<div style="background:#18181b;color:#fff;padding:14px 24px;font-weight:600">Demo Shop <span style="opacity:.6;font-weight:400">· the app under test</span></div>
<div style="padding:24px"><h2 style="margin:0 0 8px">Search products</h2><input placeholder="Search…" style="padding:8px;width:320px">
<p style="color:#52525b">Path ${req.url.replace(/[<>&]/g, '')}</p><div style="display:flex;gap:12px">${['Shirt', 'Mug', 'Cap']
    .map((x) => `<div style="background:#fff;border:1px solid #e4e4e7;border-radius:8px;padding:16px;width:120px">${x}<br><b>Rp 49.000</b></div>`)
    .join('')}</div></div></body>`);
});
await new Promise((ok, fail) => appServer.once('error', fail).listen(appPort, '127.0.0.1', ok));

// call is a Connect JSON call to the throwaway server (from node: no Origin).
async function call(method, body) {
  const res = await fetch(`${server}/san.acceptance.v1.${method}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  const json = await res.json();
  if (!res.ok) throw new Error(`${method}: ${JSON.stringify(json)}`);
  return json;
}

const consoleErrors = [];
// Network errors the dead-port check causes on purpose.
let expectNetErrors = false;
let context;
let browser;
let base;
let profile;
let panel; // the side panel page, once the side panel checks start
if (asExtension) {
  const dist = resolve(target);
  profile = mkdtempSync(join(tmpdir(), 'san-acceptance-e2e-'));
  context = await chromium.launchPersistentContext(profile, {
    channel: 'chromium',
    viewport: { width: 1280, height: 900 },
    // --enable-unsafe-extension-debugging: Extensions.triggerAction (the
    // toolbar click, which grants activeTab) over the browser CDP session.
    args: [`--disable-extensions-except=${dist}`, `--load-extension=${dist}`, '--enable-unsafe-extension-debugging'],
  });
  const worker = context.serviceWorkers()[0] ?? (await context.waitForEvent('serviceworker', { timeout: 30_000 }));
  base = `chrome-extension://${new URL(worker.url()).host}`;
  console.log('ok   extension loaded:', base);
} else {
  browser = await chromium.launch();
  context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  base = target.replace(/\/+$/, '');
}

const page = await context.newPage();
page.on('console', (m) => {
  if (m.type() !== 'error') return;
  if (expectNetErrors && /net::ERR_CONNECTION_REFUSED/.test(m.text())) return;
  consoleErrors.push(m.text());
});
page.on('pageerror', (e) => consoleErrors.push(String(e)));

let step = 0;
async function check(name, fn) {
  step++;
  try {
    await fn();
    console.log(`ok   ${step}. ${name}`);
  } catch (e) {
    console.log(`FAIL ${step}. ${name}: ${e.message.split('\n')[0]}`);
    await page.screenshot({ path: join(shots, `failed-${step}.png`) }).catch(() => {});
    if (panel && panel !== page) await panel.screenshot({ path: join(shots, `failed-${step}-panel.png`) }).catch(() => {});
    await finish(1);
  }
}

async function finish(code) {
  if (consoleErrors.length) {
    console.log('console errors:\n  ' + consoleErrors.join('\n  '));
    code = code || 1;
  } else {
    console.log('ok   no console errors');
  }
  await context.close();
  await browser?.close();
  appServer.close();
  if (profile) rmSync(profile, { recursive: true, force: true });
  process.exit(code);
}

const tid = (id) => page.getByTestId(id);
// shot closes the toasts first, so they do not cover what is shown.
const shot = async (name, opts = {}) => {
  for (const b of await page.locator('[data-scope="toast"][data-part="close-trigger"]').all()) await b.click().catch(() => {});
  await page.waitForTimeout(250);
  await page.screenshot({ path: join(shots, prefix + name + '.png'), ...opts });
};
const expectText = async (locator, re, timeout = 10_000) => {
  const until = Date.now() + timeout;
  for (;;) {
    const text = await locator.innerText().catch(() => '');
    if (re.test(text)) return text;
    if (Date.now() > until) throw new Error(`want ${re}, got ${JSON.stringify(text.slice(0, 200))}`);
    await page.waitForTimeout(150);
  }
};

const prefix = asExtension ? 'ext_' : '';

await check('All projects: cards and sidebar load, connected', async () => {
  await page.goto(`${base}/app.html#/`);
  await tid('project-card-1').waitFor();
  await expectText(tid('conn-status'), /Connected/);
  await expectText(tid('nav-project-1'), /Demo Shop\s*2/);
  await expectText(tid('project-card-1'), /7 scenarios/);
  await page.waitForTimeout(300);
  await shot('1_projects');
});

await check('Scenarios tab: stats, tag strip, rows with pills and warnings', async () => {
  await tid('project-card-1').click();
  await tid('scenario-table').waitFor();
  await expectText(tid('scenario-stats'), /7\s*scenarios/);
  await expectText(tid('tag-strip'), /checkout/);
  await expectText(tid('scenario-row-DM-002'), /approved but failing/);
  await expectText(tid('scenario-row-DM-006'), /failing/);
  const pill = tid('scenario-row-DM-002').locator('[data-pill="U"]');
  if ((await pill.getAttribute('data-outcome')) !== 'fail') throw new Error('DM-002 U pill is not failed');
  await expectText(tid('unknown-tests'), /1 test without a scenario/);
});

await check('Scenarios tab: filters (search, status, warnings only)', async () => {
  await tid('filter-search').fill('cart');
  await page.waitForFunction(() => document.querySelectorAll('[data-testid^="scenario-row-"]').length === 2);
  await tid('filter-search').fill('');
  await tid('filter-status').selectOption({ label: 'Status: rejected' });
  await page.waitForFunction(() => document.querySelectorAll('[data-testid^="scenario-row-"]').length === 1);
  await tid('filter-status').selectOption({ label: 'Status: All' });
  await tid('filter-warnings').click();
  await page.waitForFunction(() => {
    const rows = [...document.querySelectorAll('[data-testid^="scenario-row-"]')];
    return rows.length > 0 && rows.length < 7 && rows.every((r) => r.textContent.includes('⚠'));
  });
  await tid('filter-warnings').click();
  await page.waitForFunction(() => document.querySelectorAll('[data-testid^="scenario-row-"]').length === 7);
});

await check('Run tests menu opens (by type, by tag, only failing)', async () => {
  await tid('run-tests').click();
  await tid('run-menu').waitFor();
  await page.waitForTimeout(600);
  await expectText(tid('run-menu'), /Run by type[\s\S]*Unit[\s\S]*Run by tag[\s\S]*Only failing \(2\)/);
  await shot('2_scenarios');
});

await check('Run tests > Unit: the live run page counts up and finishes', async () => {
  await tid('run-type-1').click();
  await tid('run-title').waitFor();
  await expectText(tid('run-state'), /running/, 5000);
  await tid('run-output').waitFor();
  // While it runs: a test is running or done, the output streams.
  await expectText(tid('run-output'), /=== RUN|--- PASS|--- FAIL/, 10_000);
  await page.waitForTimeout(1500);
  await shot('4_run_live');
  await page.waitForFunction(() => document.querySelector('[data-testid="run-state"]')?.getAttribute('data-state') !== 'RUNNING', null, {
    timeout: 60_000,
  });
  const state = await tid('run-state').getAttribute('data-state');
  if (state !== 'FAILED') throw new Error(`run ended ${state}, want FAILED (DM-002 fails)`);
  const done = await tid('run-counters').locator('[data-counter="done"]').innerText();
  if (!/5\/5/.test(done)) throw new Error(`done counter ${JSON.stringify(done)}`);
  await expectText(tid('run-rows'), /DM-002[\s\S]*fail/);
  await expectText(tid('other-tests'), /TestHelperSum/);
  await shot('4_run_finished');
});

await check('Watch toggle: SetWatch on shows "Watching · unit" on the card, then off', async () => {
  await page.goto(`${base}/app.html#/p/1`);
  await tid('scenario-table').waitFor();
  await tid('watch-switch').click();
  await page.waitForFunction(() => document.querySelector('[data-testid="watch-switch"]')?.getAttribute('data-state') === 'checked');
  await page.goto(`${base}/app.html#/`);
  await expectText(tid('watching-1'), /Watching · unit/);
  await page.goto(`${base}/app.html#/p/1/runs`);
  await tid('watch-switch').click();
  await page.waitForFunction(() => document.querySelector('[data-testid="watch-switch"]')?.getAttribute('data-state') === 'unchecked');
});

await check('Runs tab lists the runs and the manual session', async () => {
  await tid('tab-runs').click();
  await tid('runs-table').waitFor();
  await expectText(tid('runs-table'), /Session #3[\s\S]*Run #2[\s\S]*Run #1/);
  await shot('runs');
});

await check('Settings tab: file path, commands, URL patterns', async () => {
  await tid('tab-settings').click();
  await tid('settings').waitFor();
  await expectText(tid('config-file'), /san_acceptance\.yaml/);
  await expectText(tid('config-tests'), /go test -json -count=1 -tags integration/);
  await expectText(tid('settings'), new RegExp(`127\\.0\\.0\\.1:${appPort}`));
  await shot('settings');
});

await check('Scenario page: failure, coverage, history, decision log', async () => {
  await page.goto(`${base}/app.html#/p/1/s/DM-002`);
  await tid('scenario-title').waitFor();
  await expectText(tid('latest-failure'), /want total 30000, got 29000/);
  await expectText(tid('coverage'), /✗ 0\/1/);
  await expectText(tid('history'), /Run #/);
  await expectText(tid('decisions'), /Totals include the delivery fee/);
  await shot('3_scenario', { fullPage: true });
});

await check('Scenario page: screenshots from /shots load', async () => {
  await page.goto(`${base}/app.html#/p/1/s/DM-001`);
  await tid('screenshots').waitFor();
  await page.waitForFunction(() => {
    const img = document.querySelector('[data-testid="screenshots"] img');
    return img && img.complete && img.naturalWidth > 0;
  });
  await shot('3_scenario_shots', { fullPage: true });
});

await check('Add a decision', async () => {
  await tid('add-decision').click();
  await tid('decision-note').fill('Checked again after the e2e run');
  await tid('decision-save').click();
  await expectText(tid('decisions'), /Checked again after the e2e run/);
});

await check('Edit drawer: change the status with a note, Save writes it', async () => {
  await page.goto(`${base}/app.html#/p/1/s/DM-003`);
  await tid('edit-scenario').click();
  await tid('edit-drawer').waitFor();
  await tid('edit-status').selectOption({ label: 'approved' });
  await tid('status-note-box').waitFor();
  await tid('edit-note').fill('Search checked on staging');
  await page.waitForTimeout(400);
  await shot('5_edit_drawer');
  await tid('edit-save').click();
  await tid('edit-drawer').waitFor({ state: 'detached' });
  await expectText(tid('status-menu'), /approved/);
  await expectText(tid('decisions'), /built → approved[\s\S]*Search checked on staging/);
});

await check('New scenario uses the drawer and opens the new page', async () => {
  await tid('new-scenario').count(); // header only on tabs
  await page.goto(`${base}/app.html#/p/1`);
  await tid('new-scenario').click();
  await tid('edit-title').fill('Apply a discount code');
  await tid('edit-tags').fill('checkout');
  await tid('edit-tags').press('Enter');
  await tid('edit-situation').fill('A cart and a valid code');
  await tid('edit-save').click();
  await page.waitForFunction(() => location.hash.startsWith('#/p/1/s/DM-'));
  await expectText(tid('scenario-title'), /Apply a discount code/);
  // The new file is untracked (also on a subst drive or through a link).
  await expectText(tid('file-state'), /uncommitted/);
});

await check('An old run keeps its full output (the log, not only the latest lines)', async () => {
  await page.goto(`${base}/app.html#/p/1/runs/1`);
  await tid('run-title').waitFor();
  await expectText(tid('run-output'), /=== RUN\s+TestShop[\s\S]*--- FAIL: TestShop\/DM-002_checkout[\s\S]*FAIL/);
});

await check('Indonesian (ID): every label switches', async () => {
  await page.goto(`${base}/app.html#/p/1`);
  await tid('scenario-table').waitFor();
  await tid('lang-switch').locator('[data-value="id"]').click();
  await expectText(tid('nav-all'), /Semua proyek/);
  await expectText(tid('tab-runs').locator('xpath=..'), /Skenario[\s\S]*Run[\s\S]*Pengaturan/);
  await expectText(tid('scenario-row-DM-002'), /disetujui tapi gagal/);
  await page.waitForTimeout(300);
  await shot('2_scenarios_id');
});

await check('Dark mode: html.dark and persisted after reload', async () => {
  await tid('theme-switch').locator('[data-value="dark"]').click();
  await page.waitForFunction(() => document.documentElement.classList.contains('dark'));
  await page.reload();
  await tid('scenario-table').waitFor();
  if (!(await page.evaluate(() => document.documentElement.classList.contains('dark')))) throw new Error('dark not kept');
  await expectText(tid('nav-all'), /Semua proyek/);
  await page.waitForTimeout(300);
  await shot('2_scenarios_dark_id');
  await tid('lang-switch').locator('[data-value="en"]').click();
  await page.waitForTimeout(200);
  await shot('2_scenarios_dark');
  await page.goto(`${base}/app.html#/p/1/s/DM-002`);
  await tid('scenario-title').waitFor();
  await page.waitForTimeout(300);
  await shot('3_scenario_dark', { fullPage: true });
  await tid('theme-switch').locator('[data-value="light"]').click();
  await page.waitForFunction(() => !document.documentElement.classList.contains('dark'));
});

await check('Server address: a dead port shows "Disconnected, retrying", then back', async () => {
  const good = await page.evaluate(() => localStorage.getItem('san_acceptance.server'));
  expectNetErrors = true;
  await tid('conn-status').click();
  await tid('server-input').fill('http://127.0.0.1:17999');
  await tid('server-save').click();
  await expectText(tid('conn-status'), /Disconnected, retrying/, 10_000);
  if ((await tid('conn-status').getAttribute('data-state')) !== 'disconnected') throw new Error('state not disconnected');
  await tid('conn-status').click();
  await tid('server-input').fill(good ?? server);
  await tid('server-save').click();
  await expectText(tid('conn-status'), /Connected/, 20_000);
  expectNetErrors = false;
});

// ---- the side panel ---------------------------------------------------------------
//
// From vite preview the panel page gets the tab's address as ?url=. In the
// extension the app under test is a real tab (window W) and the panel page
// runs in a window of its own with ?window=W, so it follows W's active tab
// as the real side panel follows its window's.

const appUrl = `http://127.0.0.1:${appPort}/products/3`;
const otherUrl = `http://localhost:${appPort}/blog`;
let appTab; // extension: { id, windowId } of the app's tab
let extId;
const ptid = (id) => panel.getByTestId(id);
const closeToasts = async (p = panel) => {
  for (const b of await p.locator('[data-scope="toast"][data-part="close-trigger"]').all()) await b.click().catch(() => {});
};
const pshot = async (name) => {
  await closeToasts();
  await panel.waitForTimeout(300);
  await panel.screenshot({ path: join(shots, prefix + name + '.png') });
};
const rows = () => panel.locator('[data-testid^="panel-row-"], [data-testid^="panel-mark-"]');
const failingNow = async () => (await call('ProjectService/GetProject', { projectId: '1' })).project.failing ?? 0;
const badge = (tabId) => page.evaluate((id) => chrome.action.getBadgeText({ tabId: id }), tabId);
const badgeColor = (tabId) => page.evaluate((id) => chrome.action.getBadgeBackgroundColor({ tabId: id }), tabId);
const until = async (what, fn, timeout = 15_000) => {
  const end = Date.now() + timeout;
  let last;
  for (;;) {
    last = await fn();
    if (last === true) return;
    if (Date.now() > end) throw new Error(`${what}: last ${JSON.stringify(last)}`);
    await page.waitForTimeout(200);
  }
};

// mark opens a row, picks the outcome, types the note and saves.
async function mark(id, outcome, note) {
  await closeToasts();
  await ptid(`panel-row-${id}`).click();
  await ptid(`panel-mark-${id}`).waitFor();
  await ptid(`mark-${outcome}`).click();
  if (note !== undefined) await ptid('mark-note').fill(note);
  await ptid('mark-save').click();
  await ptid(`panel-row-${id}`).waitFor();
  await until(`${id} marked ${outcome}`, async () => (await ptid(`panel-row-${id}`).getAttribute('data-marked')) === outcome || 'not yet');
}

if (asExtension) {
  await check('Side panel: the full-page link reuses the open app.html tab', async () => {
    extId = new URL(base).host;
    const p = await context.newPage();
    await p.goto(`${base}/sidepanel.html`);
    await p.getByTestId('panel-open-page').click();
    await p.waitForTimeout(800);
    const pages = context.pages().filter((x) => x.url().startsWith(`${base}/app.html`));
    if (pages.length !== 1) throw new Error(`want 1 app.html tab, got ${pages.length}`);
    await p.close();
  });

  await check('Side panel: the app tab is matched, the badge shows the failing count in red', async () => {
    // The app under test in a tab of the page's window.
    appTab = await page.evaluate(async (url) => {
      const w = (await chrome.windows.getCurrent()).id;
      const t = await chrome.tabs.create({ windowId: w, url, active: true });
      return { id: t.id, windowId: w };
    }, appUrl);
    const opened = context.waitForEvent('page', { predicate: (p) => p.url().includes('sidepanel.html?window='), timeout: 10_000 });
    await page.evaluate(
      ({ base, w }) => chrome.windows.create({ url: `${base}/sidepanel.html?window=${w}`, width: 440, height: 900 }),
      { base, w: appTab.windowId },
    );
    panel = await opened;
    panel.on('console', (m) => m.type() === 'error' && consoleErrors.push('panel: ' + m.text()));
    panel.on('pageerror', (e) => consoleErrors.push('panel: ' + String(e)));
    await panel.setViewportSize({ width: 420, height: 900 });
    await expectText(ptid('panel-project'), new RegExp(`Demo Shop[\\s\\S]*127\\.0\\.0\\.1:${appPort}/\\*`));
    const failing = String(await failingNow());
    await until('badge = failing count', async () => (await badge(appTab.id)) === failing || (await badge(appTab.id)));
    const [r, g, b] = await badgeColor(appTab.id);
    if (!(r > 200 && g < 60 && b < 60)) throw new Error(`badge colour ${[r, g, b]} is not red`);
    const title = await page.evaluate((id) => chrome.action.getTitle({ tabId: id }), appTab.id);
    if (!title.includes(`Demo Shop: ${failing} failing`)) throw new Error(`badge title ${JSON.stringify(title)}`);
  });
} else {
  await check('Side panel: the tab URL (?url=) is matched to Demo Shop', async () => {
    await page.setViewportSize({ width: 420, height: 900 });
    await page.goto(`${base}/sidepanel.html?url=${encodeURIComponent(appUrl)}`);
    panel = page;
    await expectText(ptid('panel-project'), new RegExp(`Demo Shop[\\s\\S]*127\\.0\\.0\\.1:${appPort}/\\*`));
  });
}

await check('Side panel: no session yet, filters All / Not tested / Failing and tag chips', async () => {
  await ptid('session-none').waitFor();
  const failing = await failingNow();
  await expectText(ptid('panel-filters'), new RegExp(`All 8[\\s\\S]*Not tested 8[\\s\\S]*Failing ${failing}`));
  await expectText(ptid('panel-tags'), /checkout[\s\S]*smoke/);
  if ((await rows().count()) !== 8) throw new Error(`${await rows().count()} rows, want 8`);
  const pill = ptid('panel-row-DM-002').locator('[data-pill="U"]');
  if ((await pill.getAttribute('data-outcome')) !== 'fail') throw new Error('DM-002 U pill is not failed');
  await pshot('6_sidepanel');
});

if (asExtension) {
  await check('Screenshot tab: refused without activeTab, works after the toolbar click', async () => {
    await ptid('panel-row-DM-003').click();
    await ptid('panel-mark-DM-003').waitFor();
    // Only the 127.0.0.1 host permission so far: Chrome wants activeTab or <all_urls>.
    await ptid('mark-screenshot').click();
    await ptid('shot-refused').waitFor();
    await expectText(ptid('shot-refused'), /Allow screenshots/);
    // The toolbar click on the app's tab (Extensions.triggerAction) grants activeTab.
    const cdp = await context.browser().newBrowserCDPSession();
    const { targetInfos } = await cdp.send('Target.getTargets', { filter: [{ type: 'tab' }] });
    const tabTarget = targetInfos.find((t) => t.url === appUrl);
    if (!tabTarget) throw new Error('no tab target for the app');
    await cdp.send('Extensions.triggerAction', { id: extId, targetId: tabTarget.targetId });
    await cdp.detach();
    // The click opened the real side panel too (action.onClicked -> sidePanel.open).
    await until('a side panel open', async () => {
      const n = (await page.evaluate(() => chrome.runtime.getContexts({ contextTypes: ['SIDE_PANEL'] }))).length;
      return n > 0 || n;
    });
    await ptid('mark-screenshot').click();
    await ptid('mark-shots').locator('[data-shot="new"]').first().waitFor();
    await ptid('shot-refused').waitFor({ state: 'detached' });
    // The app navigates within its site: the grant stays, and the open
    // scenario with its unsaved screenshot stays too.
    await page.evaluate(({ id, url }) => chrome.tabs.update(id, { url }), { id: appTab.id, url: appUrl.replace('/3', '/4') });
    await until('the app navigated', async () => (await page.evaluate((id) => chrome.tabs.get(id), appTab.id)).status === 'complete' || 'loading');
    await expectText(ptid('panel-url'), /products\/4/);
    await ptid('mark-screenshot').click();
    await until('a second shot after the navigation', async () => (await ptid('mark-shots').locator('[data-shot="new"]').count()) === 2 || 'waiting');
    if (await ptid('shot-refused').count()) throw new Error('refused after a same-site navigation');
  });
}

await check('Mark DM-003 Pass with a note and screenshots (one removed): the first mark starts a session', async () => {
  if (!(await ptid('panel-mark-DM-003').count())) await ptid('panel-row-DM-003').click();
  await ptid('panel-mark-DM-003').waitFor();
  await ptid('mark-pass').click();
  await ptid('mark-note').fill('Search finds the mug from the shop page');
  const before = await ptid('panel-mark-DM-003').locator('[data-shot="new"]').count();
  await ptid('mark-screenshot').click();
  await until('two more shots', async () => (await ptid('panel-mark-DM-003').locator('[data-shot="new"]').count()) === before + 1 || 'waiting');
  await ptid('mark-screenshot').click();
  await until('three shots', async () => (await ptid('panel-mark-DM-003').locator('[data-shot="new"]').count()) === before + 2 || 'waiting');
  await closeToasts();
  await pshot('6_sidepanel_mark');
  await ptid('shot-remove').first().click();
  const keep = before + 1;
  await until('one removed', async () => (await ptid('panel-mark-DM-003').locator('[data-shot="new"]').count()) === keep || 'waiting');
  await ptid('mark-save').click();
  await ptid('panel-row-DM-003').waitFor();
  await until('DM-003 marked pass', async () => (await ptid('panel-row-DM-003').getAttribute('data-marked')) === 'pass' || 'not yet');
  await expectText(ptid('session-title'), /Test session #\d+/);
  await expectText(ptid('session-marked'), /1 of 8 marked/);
  const sess = (await call('ProjectService/GetProject', { projectId: '1' })).project.activeSession;
  if (sess?.trigger !== 'TRIGGER_SIDE_PANEL') throw new Error(`session ${JSON.stringify(sess)}`);
  const run = await call('RunService/GetRun', { runId: sess.id });
  const r = run.results.find((x) => x.scenarioId === 'DM-003');
  if (r?.outcome !== 'OUTCOME_PASS' || r.note !== 'Search finds the mug from the shop page' || r.screenshots?.length !== keep) {
    throw new Error(`stored mark ${JSON.stringify(r)}`);
  }
});

await check('Mark DM-004 Fail and DM-005 Skip, then DM-005 again as Pass (the mark is replaced)', async () => {
  await mark('DM-004', 'fail', 'The card form refuses a valid card');
  await mark('DM-005', 'skip');
  await expectText(ptid('session-marked'), /3 of 8 marked/);
  await mark('DM-005', 'pass');
  await expectText(ptid('session-marked'), /3 of 8 marked/);
  await ptid('panel-row-DM-003').click();
  await expectText(ptid('panel-marked-as'), /Marked pass in this session · \d+ screenshots? saved/);
  if ((await ptid('mark-note').inputValue()) !== 'Search finds the mug from the shop page') throw new Error('the saved note is not shown');
  await ptid('panel-row-DM-004').click(); // closes DM-003, opens DM-004
  await ptid('panel-mark-DM-004').waitFor();
  await ptid('panel-row-DM-003').waitFor();
  await ptid('mark-close').click();
  await ptid('panel-row-DM-004').waitFor();
});

await check('Filters: Not tested in this session, Failing, a tag chip', async () => {
  await ptid('filter-not-tested').click();
  await until('5 not tested', async () => (await rows().count()) === 5 || (await rows().count()));
  for (const id of ['DM-003', 'DM-004', 'DM-005']) if (await ptid(`panel-row-${id}`).count()) throw new Error(`${id} is listed as not tested`);
  await ptid('filter-failing').click();
  const failing = await failingNow();
  await until('failing rows', async () => (await rows().count()) === failing || (await rows().count()));
  await ptid('panel-row-DM-004').waitFor();
  await ptid('filter-all').click();
  await ptid('panel-tag-checkout').click();
  await until('checkout rows', async () => (await rows().count()) === 4 || (await rows().count()));
  await ptid('panel-tag-checkout').click();
  await until('all rows', async () => (await rows().count()) === 8 || (await rows().count()));
});

if (asExtension) {
  await check('Badge follows a mark: the manual fail makes the red count grow', async () => {
    const failing = String(await failingNow());
    await until('badge = failing', async () => (await badge(appTab.id)) === failing || (await badge(appTab.id)));
  });
}

await check('The screenshot and the note show on the scenario page', async () => {
  const p = asExtension ? page : await context.newPage();
  await p.goto(`${base}/app.html#/p/1/s/DM-003`);
  await p.getByTestId('screenshots').waitFor();
  await p.waitForFunction(() => {
    const imgs = [...document.querySelectorAll('[data-testid="screenshots"] img')];
    return imgs.length > 0 && imgs.every((i) => i.complete && i.naturalWidth > 0);
  });
  await expectText(p.getByTestId('history'), /Search finds the mug from the shop page/);
  if (p !== page) await p.close();
});

await check('A run going: the run strip counts up (and the badge in blue), then the red count', async () => {
  const started = await call('RunService/StartRun', { projectId: '1', types: ['TEST_TYPE_UNIT'], trigger: 'TRIGGER_CLI' });
  const runId = started.run.id;
  await ptid('run-strip').waitFor({ timeout: 10_000 });
  await expectText(ptid('run-strip'), /Running Unit \d+\/\d+/);
  if (asExtension) {
    await until('blue badge', async () => /^\d+\/\d+$/.test(await badge(appTab.id)) || (await badge(appTab.id)));
    const [r, g, b] = await badgeColor(appTab.id);
    if (!(b > 200 && r < 80)) throw new Error(`running badge colour ${[r, g, b]} is not blue`);
  }
  await expectText(ptid('run-strip'), /1 fail/, 20_000);
  await pshot('6_sidepanel_run');
  await ptid('run-strip').waitFor({ state: 'detached', timeout: 60_000 });
  const run = await call('RunService/GetRun', { runId });
  if (run.run.state !== 'RUN_STATE_FAILED') throw new Error(`run ended ${run.run.state}`);
  if (asExtension) {
    const failing = String(await failingNow());
    await until('red badge after the run', async () => (await badge(appTab.id)) === failing || (await badge(appTab.id)));
  }
});

await check('End closes the session; the next mark would start a new one', async () => {
  await closeToasts();
  const sid = (await call('ProjectService/GetProject', { projectId: '1' })).project.activeSession.id;
  await ptid('session-end').click();
  await ptid('session-none').waitFor();
  const run = await call('RunService/GetRun', { runId: sid });
  if (run.run.state !== 'RUN_STATE_FAILED' || !run.run.finishedAt) throw new Error(`ended session ${JSON.stringify(run.run)}`);
  await expectText(ptid('panel-filters'), /Not tested 8/);
});

await check('Indonesian and dark: the panel switches', async () => {
  await ptid('panel-row-DM-001').click();
  await ptid('panel-mark-DM-001').waitFor();
  await ptid('lang-switch').locator('[data-value="id"]').click();
  await expectText(ptid('panel-filters'), /Semua 8[\s\S]*Belum dites 8/);
  await expectText(ptid('panel-mark-DM-001'), /Lulus[\s\S]*Gagal[\s\S]*Lewati/);
  await pshot('6_sidepanel_id');
  await ptid('lang-switch').locator('[data-value="en"]').click();
  await ptid('theme-switch').locator('[data-value="dark"]').click();
  await panel.waitForFunction(() => document.documentElement.classList.contains('dark'));
  await pshot('6_sidepanel_dark');
  await ptid('theme-switch').locator('[data-value="light"]').click();
  await panel.waitForFunction(() => !document.documentElement.classList.contains('dark'));
});

await check('Another tab without a match: "Add this URL to a project" adds it to Demo Blog', async () => {
  if (asExtension) {
    // A tab switch in the followed window.
    appTab.other = await page.evaluate(
      async ({ url, w }) => (await chrome.tabs.create({ windowId: w, url, active: true })).id,
      { url: otherUrl, w: appTab.windowId },
    );
  } else {
    await panel.goto(`${base}/sidepanel.html?url=${encodeURIComponent(otherUrl)}`);
  }
  await ptid('panel-no-match').waitFor();
  await expectText(ptid('panel-url'), new RegExp(`localhost:${appPort}/blog`));
  if ((await ptid('add-url-pattern').inputValue()) !== `http://localhost:${appPort}/*`) throw new Error('pattern not offered');
  await ptid('add-url-project').selectOption({ label: 'BG · Demo Blog' });
  await pshot('6_sidepanel_add_url');
  await ptid('add-url-save').click();
  await expectText(ptid('panel-project'), new RegExp(`Demo Blog[\\s\\S]*localhost:${appPort}/\\*`));
  const cfg = await call('ProjectService/GetProject', { projectId: '2' });
  if (!cfg.config.urls.includes(`http://localhost:${appPort}/*`)) throw new Error(`blog urls ${cfg.config.urls}`);
  if (asExtension) {
    // The badge follows the new pattern: Demo Blog, nothing failing, no text.
    const title = () => page.evaluate((id) => chrome.action.getTitle({ tabId: id }), appTab.other);
    await until('the blog tab names Demo Blog', async () => (await title()) === 'Demo Blog: nothing failing' || (await title()));
    if ((await badge(appTab.other)) !== '') throw new Error('a badge on the blog tab');
    // Back to the app's tab: the panel follows.
    await page.evaluate((id) => chrome.tabs.update(id, { active: true }), appTab.id);
    await expectText(ptid('panel-project'), /Demo Shop/);
  }
});

await finish(0);
