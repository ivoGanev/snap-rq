// Renders the app's icons from design/logo.svg. Run it through
// `wails3 task generate:icons:from-svg`, which then builds the .icns and .ico
// from what it writes.
//
//   build/appicon.png, build/darwin/dmg-file-icon.png
//       1024 px, the logo on Apple's icon grid: an 824 px rounded square
//       centred on a transparent canvas, as macOS shows it.
//   build/appicon-filled.png
//       1024 px, the rounded square filling the canvas, as Windows and Linux
//       icons do; the .ico and the Linux icon are made from it.
//   build/appicon.icon/Assets/snaprq-logo.svg
//       the mark alone, for Icon Composer (macOS 26): the icon's fill is the
//       logo's background, and macOS draws the shape and glass itself.
//   frontend/public/favicon.svg
//       the logo for the window and browser tab.
//
// The PNGs are drawn by the Chromium Playwright installs for the end-to-end
// tests, so the vector logo is drawn at full size, never scaled up.

import { createRequire } from 'node:module';
import { readFileSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const { chromium } = createRequire(join(root, 'frontend', 'package.json'))('@playwright/test');

const CANVAS = 1024;

// Apple's macOS icon grid: the shape inside a 1024 canvas. The mark keeps
// MARK_MARGIN to the plate's edges, so the rounded corners (which reach about
// 54 px in) never cut into it.
const PLATE = 824;
const RADIUS = 185.4;
const MARK_MARGIN = 78;
const MARK_SHARE = (PLATE - 2 * MARK_MARGIN) / PLATE;

// Windows and Linux: the plate fills the canvas, with smaller corners, and the
// mark takes FILLED_MARK_SHARE of its width.
const FILLED_RADIUS = 123;
const FILLED_MARK_SHARE = 0.85;

// The mark is measured, so resizing it inside logo.svg doesn't change how big
// it is in the icons.

const logo = readFileSync(join(root, 'design', 'logo.svg'), 'utf8')
  .replace(/<\?xml[^>]*>\s*/, '')
  .replace(/<!DOCTYPE[^>]*>\s*/, '');

const background = /<rect[^>]*style="fill:(rgb\([^)]*\))[^"]*"\/>\s*/.exec(logo);
if (!background) throw new Error('design/logo.svg: expected a background <rect> as its first shape');
const mark = logo.replace(background[0], '');

function sized(svg, size) {
  return svg.replace('width="100%" height="100%"', `width="${size}" height="${size}"`);
}

// markFraction is how much of logo.svg's width or height the mark takes.
async function markFraction(page) {
  await page.setViewportSize({ width: 1000, height: 1000 });
  await page.setContent(`<!doctype html><html><body style="margin:0">${sized(logo, 1000)}</body></html>`);
  return page.evaluate(() => {
    const svg = document.querySelector('svg').getBoundingClientRect();
    const mark = document.querySelector('svg g, svg path').getBoundingClientRect();
    return Math.max(mark.width, mark.height) / Math.max(svg.width, svg.height);
  });
}

async function renderPlate(page, out, { plate, radius, logoSize }) {
  await page.setViewportSize({ width: CANVAS, height: CANVAS });
  const inset = (CANVAS - plate) / 2;
  await page.setContent(`<!doctype html><html><body style="margin:0;background:transparent">
    <div id="icon" style="position:relative;width:${CANVAS}px;height:${CANVAS}px">
      <div style="position:absolute;left:${inset}px;top:${inset}px;width:${plate}px;height:${plate}px;
                  border-radius:${radius}px;overflow:hidden;background:${background[1]};
                  display:flex;align-items:center;justify-content:center">${sized(logo, logoSize)}</div>
    </div></body></html>`);
  await page.locator('#icon').screenshot({ path: out, omitBackground: true });
}

// Icon Composer wants sRGB components from 0 to 1.
function iconComposerFill(rgb) {
  const [r, g, b] = rgb.match(/\d+/g).map((n) => (Number(n) / 255).toFixed(5));
  return `srgb:${r},${g},${b},1.00000`;
}

let fraction;
const browser = await chromium.launch();
try {
  const page = await browser.newPage();
  fraction = await markFraction(page);
  const mac = { plate: PLATE, radius: RADIUS, logoSize: (PLATE * MARK_SHARE) / fraction };
  await renderPlate(page, join(root, 'build', 'appicon.png'), mac);
  await renderPlate(page, join(root, 'build', 'darwin', 'dmg-file-icon.png'), mac);
  const filled = { plate: CANVAS, radius: FILLED_RADIUS, logoSize: (CANVAS * FILLED_MARK_SHARE) / fraction };
  await renderPlate(page, join(root, 'build', 'appicon-filled.png'), filled);
} finally {
  await browser.close();
}

writeFileSync(join(root, 'build', 'appicon.icon', 'Assets', 'snaprq-logo.svg'), sized(mark, CANVAS));

const iconJson = join(root, 'build', 'appicon.icon', 'icon.json');
const icon = JSON.parse(readFileSync(iconJson, 'utf8'));
icon.fill = { solid: iconComposerFill(background[1]) };
for (const group of icon.groups) {
  for (const layer of group.layers) {
    if (layer.name === 'snaprq-logo') {
      layer['image-name'] = 'snaprq-logo.svg';
      layer.position = { scale: Number((MARK_SHARE / fraction).toFixed(3)), 'translation-in-points': [0, 0] };
    }
  }
}
// Icon Composer writes "key" : value; keeping its layout keeps the diff to what changed.
writeFileSync(iconJson, JSON.stringify(icon, null, 2).replace(/": /g, '" : ') + '\n');

writeFileSync(join(root, 'frontend', 'public', 'favicon.svg'), sized(logo, 64));

console.log('icons rendered from design/logo.svg');
