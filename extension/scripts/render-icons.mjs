// Renders public/icons/icon.svg to the PNG sizes the manifest names
// (16, 32, 48, 128), with Playwright's Chromium (playwright-core, a
// devDependency; it uses the Chromium already installed under
// ms-playwright, nothing is downloaded).
//
//   node scripts/render-icons.mjs
//
// SAN_ACCEPTANCE_CHROMIUM may name a chrome.exe to use instead.

import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright-core';

const icons = join(dirname(fileURLToPath(import.meta.url)), '..', 'public', 'icons');
const svg = readFileSync(join(icons, 'icon.svg'), 'utf8');
const src = 'data:image/svg+xml;base64,' + Buffer.from(svg).toString('base64');

const browser = await chromium.launch({ executablePath: process.env.SAN_ACCEPTANCE_CHROMIUM || undefined });
try {
  for (const size of [16, 32, 48, 128]) {
    const page = await browser.newPage({ viewport: { width: size, height: size }, deviceScaleFactor: 1 });
    await page.setContent(
      `<html><body style="margin:0;background:transparent"><img src="${src}" width="${size}" height="${size}" style="display:block"></body></html>`,
    );
    await page.waitForFunction(() => document.images[0]?.complete);
    const out = join(icons, `icon-${size}.png`);
    await page.screenshot({ path: out, omitBackground: true, clip: { x: 0, y: 0, width: size, height: size } });
    await page.close();
    console.log(out);
  }
} finally {
  await browser.close();
}
