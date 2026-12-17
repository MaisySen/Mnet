// Local-only browser check for the design prototype. Needs Node 22+ and
// Chrome; CHROME_BIN selects the browser binary. Chrome runs headless with a
// fresh throwaway profile against a loopback server (the source files) and
// against the single-file build opened from disk. SCREENSHOT_DIR writes a
// viewport picture of every screen and state. ONLY=id,id limits the screens.
// CPU_SLOWDOWN=4 slows the page down to mimic a busy runner.
import { createServer } from 'node:http';
import { spawn, execFileSync } from 'node:child_process';
import { readFileSync, openSync, readSync, closeSync } from 'node:fs';
import { mkdtemp, readFile, rm, mkdir, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';
import { chromeWaitSnapshot, chromePressureSnapshot } from '../scripts/chrome-wait-diagnostics.mjs';
import { chromeStartupDiagnostics } from '../scripts/chrome-startup-diagnostics.mjs';
import { chromePipeDiagnostics, chromeVersionCategory, chromeProcessState } from '../scripts/chrome-pipe-diagnostics.mjs';
import { CATALOG } from './model.mjs';
import { build } from './bundle.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const ONLY = process.env.ONLY ? new Set(process.env.ONLY.split(',')) : null;
const SHOTS = process.env.SCREENSHOT_DIR || '';
const WIN = process.platform === 'win32';

// The committed single file must be exactly what bundle.mjs makes now.
const distPath = join(here, 'dist', 'index.html');
const committed = (await readFile(distPath, 'utf8')).replace(/\r\n/g, '\n');
assert.equal(committed, (await build()).replace(/\r\n/g, '\n'), 'prototype/dist/index.html is stale: run node prototype/bundle.mjs');
const csp = /<meta http-equiv="Content-Security-Policy" content="([^"]+)">/.exec(committed);
assert.ok(csp, 'single file has no Content-Security-Policy');
assert.match(csp[1], /default-src 'none'/);
assert.doesNotMatch(csp[1], /https?:|\*|'self'|unsafe-eval|connect-src/, 'single-file policy allows more than inline code and data: images');
assert.doesNotMatch(committed, /<script[^>]+src=|<link[^>]+href="(?!data:)|@import|url\(\s*['"]?https?:/i, 'single file loads something from outside itself');

const files = new Map([['/', 'index.html'], ['/index.html', 'index.html'], ['/style.css', 'style.css'], ['/app.mjs', 'app.mjs'], ['/model.mjs', 'model.mjs'], ['/qr.mjs', 'qr.mjs']]);
const types = { html: 'text/html', css: 'text/css', mjs: 'text/javascript' };
const server = createServer(async (req, res) => {
  const file = files.get(req.url.split('?')[0]);
  if (!file) { res.writeHead(404); res.end(); return; }
  try { res.setHeader('content-type', types[file.split('.').pop()]); res.end(await readFile(join(here, file))); } catch { res.writeHead(500); res.end(); }
});
await new Promise(r => server.listen(0, '127.0.0.1', r));
const origin = `http://127.0.0.1:${server.address().port}`;
const fileUrl = pathToFileURL(distPath).href;

const profile = await mkdtemp(join(tmpdir(), 'mnet-prototype-'));
const env = Object.fromEntries(Object.entries(process.env).filter(([k]) => k !== 'LD_PRELOAD' && !k.startsWith('FAKETIME')));
const bin = process.env.CHROME_BIN || 'google-chrome';
const args = ['--headless=new', '--disable-gpu', '--disable-dev-shm-usage', '--disable-background-networking', '--disable-extensions', '--disable-component-extensions-with-background-pages', '--disable-sync', '--no-first-run', '--no-default-browser-check', '--remote-debugging-pipe', `--user-data-dir=${profile}`, 'about:blank'];
if (!WIN) args.unshift('--no-sandbox');
const chrome = spawn(bin, args, { stdio: ['ignore', 'ignore', 'pipe', 'pipe', 'pipe'], env, detached: !WIN });
let next = 0, buf = '', session, transportFailure, responseSeen = false;
const pending = new Map();
const errors = [], requests = [];
const startup = chromeStartupDiagnostics();
const pipeDiagnostics = chromePipeDiagnostics();
chrome.once('spawn', () => pipeDiagnostics.spawned());
chrome.stdio[3].once('end', () => pipeDiagnostics.sendEnded());
chrome.stdio[3].once('close', () => pipeDiagnostics.sendClosed());
chrome.stdio[4].once('end', () => pipeDiagnostics.receiveEnded());
chrome.stdio[4].once('close', () => pipeDiagnostics.receiveClosed());
const readBounded = (path, limit) => { const fd = openSync(path, 'r'); try { const b = Buffer.alloc(limit + 1); return b.subarray(0, readSync(fd, b, 0, limit + 1, null)).toString('utf8'); } finally { closeSync(fd); } };
function startupContext() {
  let browserVersion = 'unavailable', childState = 'unavailable';
  try { browserVersion = chromeVersionCategory(execFileSync(bin, ['--version'], { env, timeout: 2000, maxBuffer: 4096, stdio: ['ignore', 'pipe', 'ignore'] })); } catch {}
  try { childState = chromeProcessState(readFileSync(`/proc/${chrome.pid}/stat`, 'utf8')); } catch {}
  const nodeVersion = /^v[0-9]+\.[0-9]+\.[0-9]+$/.test(process.version) ? process.version : 'unavailable';
  const platform = ['linux', 'darwin', 'win32'].includes(process.platform) ? process.platform : 'other';
  return `browserVersion=${browserVersion} nodeVersion=${nodeVersion} platform=${platform} childState=${childState} ${pipeDiagnostics.summary()} ${chromeWaitSnapshot(chrome.pid, readBounded)} ${chromePressureSnapshot(readBounded)}`;
}
// Drain Chrome's stderr so it cannot block; never print it.
chrome.stderr.on('data', chunk => startup.feed(chunk));
function failTransport(error) { transportFailure ||= error; for (const p of pending.values()) { clearTimeout(p.timer); p.reject(transportFailure); } pending.clear(); }
chrome.on('error', () => failTransport(Error('Chrome could not start')));
chrome.on('exit', () => failTransport(Error('Chrome exited during verification')));
for (const pipe of [chrome.stdio[3], chrome.stdio[4]]) pipe.on('error', () => failTransport(Error('Chrome debugging transport failed')));
const exited = new Promise(r => chrome.once('close', r));
chrome.stdio[4].setEncoding('utf8');
chrome.stdio[4].on('data', chunk => {
  pipeDiagnostics.received(chunk); responseSeen = true; buf += chunk;
  let i;
  while ((i = buf.indexOf('\0')) >= 0) {
    const m = JSON.parse(buf.slice(0, i)); buf = buf.slice(i + 1);
    if (m.id) { const p = pending.get(m.id); if (p) { pending.delete(m.id); clearTimeout(p.timer); m.error ? p.reject(Error(JSON.stringify(m.error))) : p.resolve(m.result); } continue; }
    if (m.method === 'Runtime.exceptionThrown') errors.push('exception: ' + (m.params.exceptionDetails.exception?.description || m.params.exceptionDetails.text));
    if (m.method === 'Runtime.consoleAPICalled' && ['error', 'assert', 'warning'].includes(m.params.type)) errors.push('console ' + m.params.type + ': ' + m.params.args.map(a => a.value ?? a.description ?? '').join(' '));
    if (m.method === 'Log.entryAdded' && ['error', 'warning'].includes(m.params.entry.level) && m.params.entry.source !== 'intervention') errors.push('log: ' + m.params.entry.text);
    if (m.method === 'Network.requestWillBeSent') requests.push(m.params.request.url);
  }
});
function send(method, params = {}, sid = session) {
  const id = ++next;
  return new Promise((resolve, reject) => {
    if (transportFailure) { reject(transportFailure); return; }
    const timer = setTimeout(() => { pending.delete(id); reject(Error(`CDP timeout: ${method} responseSeen=${responseSeen} childExited=${chrome.exitCode !== null || chrome.signalCode !== null} ${startup.summary()} ${startupContext()}`)); }, 15000);
    pending.set(id, { resolve, reject, timer });
    pipeDiagnostics.writing();
    chrome.stdio[3].write(JSON.stringify({ id, method, params, ...(sid ? { sessionId: sid } : {}) }) + '\0', error => pipeDiagnostics.wrote(error));
  });
}
const evaluate = async expression => { const r = await send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true }); if (r.exceptionDetails) throw Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text); return r.result.value; };
const sleep = ms => new Promise(r => setTimeout(r, ms));

// Two frames, then every finite animation done (reduced motion makes them 1 ms).
const settle = () => evaluate(`new Promise(done => requestAnimationFrame(() => requestAnimationFrame(() => {
  const finite = document.getAnimations().filter(a => a.effect && a.effect.getComputedTiming().endTime !== Infinity);
  Promise.race([Promise.all(finite.map(a => a.finished.catch(() => {}))), new Promise(r => setTimeout(r, 1500))]).then(() => done(true));
})))`);

// A real pointer press at the centre of the element, after checking that the
// element is the one a finger would hit there.
async function tap(selector) {
  await settle();
  const pos = await evaluate(`(()=>{const el=document.querySelector(${JSON.stringify(selector)});if(!el)return 'missing';if(el.disabled)return 'disabled';el.scrollIntoView({block:'center',inline:'nearest'});const r=el.getBoundingClientRect();const x=r.left+r.width/2,y=r.top+r.height/2;const hit=document.elementFromPoint(x,y);if(!hit||!(el===hit||el.contains(hit)))return 'covered by '+(hit?hit.className||hit.tagName:'nothing');const v=visualViewport;return {x:(x-v.offsetLeft)*v.scale,y:(y-v.offsetTop)*v.scale};})()`);
  assert.equal(typeof pos, 'object', `tap ${selector}: ${pos}`);
  for (const type of ['mousePressed', 'mouseReleased']) await send('Input.dispatchMouseEvent', { type, x: pos.x, y: pos.y, button: 'left', clickCount: 1 });
}
const key = async k => { for (const type of ['keyDown', 'keyUp']) await send('Input.dispatchKeyEvent', { type, key: k, code: k, windowsVirtualKeyCode: k === 'Escape' ? 27 : 9 }); };
const view = id => evaluate(`(${JSON.stringify(id)}==='multies'?document.getElementById('multies'):document.getElementById('phone-'+${JSON.stringify(id)})).dataset.view`);
const text = sel => evaluate(`(document.querySelector(${JSON.stringify(sel)})||{innerText:''}).innerText`);
async function openDrawer() { await tap('#review-open'); assert.equal(await evaluate('document.getElementById("review").open'), true, 'review drawer did not open'); }
async function jumpTo(id) { await openDrawer(); await tap(`[data-scene="${id}"]`); assert.equal(await evaluate('document.getElementById("review").open'), false, 'drawer stayed open after a jump'); }
async function show(surface) { await openDrawer(); await tap(`[data-seg="shown"][data-value="${surface}"]`); await tap('#review-close'); }

const PAGE_CHECK = (entry, width) => `(() => {
  const entry = ${JSON.stringify(entry)};
  const problems = [];
  const vis = el => el.checkVisibility({ checkVisibilityCSS: true });
  const describe = el => el.tagName.toLowerCase() + (el.className && typeof el.className === 'string' ? '.' + el.className.trim().split(/\\s+/).join('.') : '') + ' "' + (el.textContent || '').trim().slice(0, 24) + '"';
  const surface = document.querySelector('[data-surface="' + entry.show + '"]');
  if (!surface || surface.hidden || !vis(surface)) problems.push('surface ' + entry.show + ' is not shown');
  const viewEl = entry.show === 'multies' ? document.getElementById('multies') : document.getElementById('phone-' + entry.show);
  if (viewEl.dataset.view !== entry.view) problems.push('shows ' + viewEl.dataset.view + ' instead of ' + entry.view);
  if (entry.banner && viewEl.dataset.banner !== entry.banner) problems.push('banner ' + viewEl.dataset.banner + ' instead of ' + entry.banner);
  // On a phone a page wider than the screen is zoomed out, which also enlarges innerWidth, so compare with the screen itself.
  if (innerWidth !== ${width} || document.documentElement.scrollWidth > ${width}) problems.push('page is wider than the ${width} px screen: ' + document.documentElement.scrollWidth + ' px laid out, innerWidth ' + innerWidth);
  const shown = [...document.querySelectorAll('[data-surface]')].filter(s => !s.hidden && vis(s));
  for (const s of shown) {
    const root = s.querySelector('.glass, .window') || s;
    const box = root.getBoundingClientRect();
    for (const el of root.querySelectorAll('*')) {
      if (el.closest('.is-leaving') || (el.closest('svg') && el.tagName.toLowerCase() !== 'svg') || !vis(el)) continue;
      const b = el.getBoundingClientRect();
      if (!b.width || !b.height) continue;
      if (b.left < box.left - 1 || b.right > box.right + 1) { problems.push('sticks out of ' + s.dataset.surface + ': ' + describe(el)); break; }
    }
    for (const el of root.querySelectorAll('.content, .sheet, .tab-page, .mx-main, .mx-dialog')) {
      if (vis(el) && el.scrollWidth > el.clientWidth + 1) problems.push('scrolls sideways: ' + describe(el));
    }
  }
  const controls = [...document.querySelectorAll('button, input, select, textarea, a[href], [role="button"], [role="switch"], [role="radio"]')];
  for (const el of controls) {
    if (el.closest('.is-leaving') || !vis(el)) continue;
    const target = (el.type === 'radio' || el.type === 'checkbox') ? (el.closest('label') || el) : el;
    const b = target.getBoundingClientRect();
    if (b.height < 47.5 || b.width < 47.5) problems.push('small control ' + Math.round(b.width) + 'x' + Math.round(b.height) + ': ' + describe(el));
  }
  const heads = [...surface.querySelectorAll('h2, h3')].filter(h => !h.closest('.is-leaving') && vis(h) && h.textContent.trim()).filter(h => { const b = h.getBoundingClientRect(); return b.height > 0 && b.bottom > 0 && b.top < innerHeight && b.left >= 0 && b.right <= innerWidth + 1; });
  if (!heads.length) problems.push('no visible heading');
  let level = 0;
  for (const h of document.querySelectorAll('h1, h2, h3, h4, h5, h6')) {
    if (h.closest('.is-leaving') || (h.tagName !== 'H1' && !vis(h))) continue;
    const n = Number(h.tagName[1]);
    if (n > level + 1) problems.push('heading ' + h.tagName + ' after level ' + level + ': ' + describe(h));
    level = n;
  }
  if (!['details', 'technical', 'manual', 'advanced'].includes(entry.view)) {
    const words = surface.innerText.replace(/Copy address/g, '').match(/\\b(server|key|relay|peer|address)\\b/i);
    if (words) problems.push('network word on a main screen: ' + words[0]);
  }
  const slip = surface.innerText.match(/\\b(undefined|null|NaN)\\b|\\[object/);
  if (slip) problems.push('a missing value is shown as "' + slip[0] + '"');
  if (document.body.innerText.includes('\\u2014')) problems.push('em dash in visible text');
  return problems;
})()`;

const DRAWER_CHECK = `(() => {
  const d = document.getElementById('review');
  const problems = [];
  if (!d.open) return ['the drawer is not open'];
  const describe = el => el.tagName.toLowerCase() + ' "' + (el.textContent || '').trim().slice(0, 24) + '"';
  const box = d.getBoundingClientRect();
  if (box.left < -1 || box.right > innerWidth + 1 || box.top < -1) problems.push('drawer is off screen');
  if (d.scrollWidth > d.clientWidth + 1) problems.push('drawer scrolls sideways');
  for (const el of d.querySelectorAll('*')) {
    if ((el.closest('svg') && el.tagName.toLowerCase() !== 'svg') || !el.checkVisibility()) continue;
    const b = el.getBoundingClientRect();
    if (b.width && b.height && (b.left < box.left - 1 || b.right > box.right + 1)) { problems.push('sticks out of the drawer: ' + describe(el)); break; }
  }
  for (const el of d.querySelectorAll('button')) {
    if (!el.checkVisibility()) continue;
    const b = el.getBoundingClientRect();
    if (b.height < 47.5 || b.width < 47.5) problems.push('small drawer control ' + Math.round(b.width) + 'x' + Math.round(b.height) + ': ' + describe(el));
  }
  return problems;
})()`;

const widths = [[320, 640, 2], [390, 844, 2], [1280, 900, 1]];
const extraWidths = [[360, 800, 2], [412, 915, 2], [1024, 768, 1], [1366, 768, 1]];
const shotWidths = new Set([320, 390, 1024, 1280, 1366]);
let checked = 0, flows = 0, drawers = 0;
const shots = [], failures = [];
const started = Date.now();

async function shoot(name, height) {
  if (!SHOTS) return;
  if (height) await send('Input.dispatchMouseEvent', { type: 'mouseMoved', x: 1, y: height - 1 });
  await settle();
  const { data } = await send('Page.captureScreenshot', { format: 'png' });
  await writeFile(join(SHOTS, name), Buffer.from(data, 'base64'));
  shots.push(name);
}

async function load(url, width, height, scale, theme, motion = 'reduce') {
  await send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: scale, mobile: width < 720 });
  await send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-reduced-motion', value: motion }, { name: 'prefers-color-scheme', value: theme }] });
  await send('Page.navigate', { url });
  for (let n = 0; n < 100; n++) { if (await evaluate('!!(window.mnetPrototype && document.querySelector("#phone-bidur-s23 .screen"))').catch(() => false)) return; await sleep(50); }
  throw Error('prototype did not start at ' + url);
}

async function matrix(target, base) {
  for (const theme of ['light', 'dark']) {
    for (const [width, height, scale] of [...widths, ...(theme === 'light' ? extraWidths : [])]) {
      await load(`${base}?timers=0&theme=${theme}`, width, height, scale, theme);
      // The same jump the drawer's buttons call; the drawer itself is checked below.
      for (const entry of CATALOG) {
        if (ONLY && !ONLY.has(entry.id)) continue;
        await evaluate(`window.mnetPrototype.jump(${JSON.stringify(entry.id)})`);
        await settle();
        const problems = await evaluate(PAGE_CHECK(entry, width));
        for (const p of problems) failures.push(`${target} ${width}px ${theme} ${entry.id}: ${p}`);
        if (target === 'source' && shotWidths.has(width)) await shoot(`${entry.id}-${width}-${theme}.png`, height);
        checked++;
      }
      if (ONLY) continue;
      // The drawer: open it with the review button, check it, jump through it.
      await openDrawer();
      await settle();
      for (const p of await evaluate(DRAWER_CHECK)) failures.push(`${target} ${width}px ${theme} drawer: ${p}`);
      if (target === 'source' && shotWidths.has(width)) await shoot(`drawer-${width}-${theme}.png`);
      await tap('#review-close');
      for (const id of ['viewing', 'multies-add']) {
        await jumpTo(id);
        await settle();
        const entry = CATALOG.find(c => c.id === id);
        for (const p of await evaluate(PAGE_CHECK(entry, width))) failures.push(`${target} ${width}px ${theme} ${id} through the drawer: ${p}`);
      }
      drawers++;
      if (width >= 720) {
        await tap('#sample-tag');
        const note = await evaluate(`(() => { const n = document.getElementById('sample-note'); const r = n.getBoundingClientRect(); return !n.hidden && r.left >= 0 && r.right <= innerWidth && n.textContent; })()`);
        if (note !== 'Sample data only. No sign-in, VPN or remote-control action is real.') failures.push(`${target} ${width}px ${theme}: the Sample data note does not open on screen`);
        if (target === 'source' && shotWidths.has(width)) await shoot(`sample-note-${width}-${theme}.png`);
        await tap('#sample-tag');
      }
      // Keyboard: focus lands in a sheet when it opens and Escape closes it.
      await jumpTo('home');
      await tap('[data-surface="bidur-s23"] [data-focus-id="dev-sam-phone"]');
      if (!await evaluate('document.activeElement.closest(".sheet")!==null')) failures.push(`${target} ${width}px ${theme}: focus did not move into the device sheet`);
      await key('Escape');
      if (await view('bidur-s23') !== 'home') failures.push(`${target} ${width}px ${theme}: Escape did not close the sheet`);
    }
  }
}

// Natural taps through the main journeys, the way a reviewer would.
async function journeys(target, base, width, height, scale, motion = 'reduce') {
  const wide = width >= 720;
  await load(`${base}?timers=0&theme=light`, width, height, scale, 'light', motion);
  const B = '[data-surface="bidur-s23"]', S = '[data-surface="sam-phone"]', M = '[data-surface="multies"]';
  const onSam = async fn => { if (!wide) await show('sam-phone'); await fn(); if (!wide) await show('bidur-s23'); };
  // Path A: Continue with Multies, Allow, Continue, OK.
  for (const a of ['CONTINUE', 'ALLOW', 'CONTINUE_VPN', 'VPN_OK']) await tap(`${B} [data-action="${a}"]`);
  assert.equal(await view('bidur-s23'), 'home');
  assert.match(await text(`${B} .status-text`), /^Connected · Fintex$/);
  // Ask Sam, Sam declines, ask again, Sam allows, then control is separate.
  await tap(`${B} [data-focus-id="dev-sam-phone"]`); await tap(`${B} [data-action="VIEW"]`);
  assert.equal(await text(`${B} .asking h2`), 'Asking Sam…');
  await onSam(() => tap(`${S} [data-action="DECLINE_VIEW"]`));
  assert.equal(await text(`${B} .problem-title`), 'Sam declined.');
  await tap(`${B} [data-action="ASK_AGAIN"]`);
  await onSam(async () => { await tap(`${S} [data-action="ALLOW_VIEW"]`); await tap(`${S} [data-action="CAPTURE_START"]`); assert.equal(await text(`${S} .banner span`), 'Bidur is viewing'); });
  assert.equal(await evaluate(`!!document.querySelector('${B} .vbar') && !document.querySelector('${B} [data-action="RELEASE_CONTROL"]')`), true, 'viewing granted control');
  await tap(`${B} [data-action="ASK_CONTROL"]`);
  await onSam(() => tap(`${S} [data-action="ALLOW_CONTROL"]`));
  assert.equal(await evaluate(`!!document.querySelector('${B} [data-action="RELEASE_CONTROL"]')`), true, 'control was not granted');
  await onSam(() => tap(`${S} [data-action="STOP"]`));
  assert.equal(await view('bidur-s23'), 'home');
  // A cancelled request disappears from Sam's phone, so it cannot be allowed late.
  await tap(`${B} [data-focus-id="dev-sam-phone"]`); await tap(`${B} [data-action="VIEW"]`); await tap(`${B} [data-action="CANCEL_ASK"]`);
  assert.notEqual(await view('sam-phone'), 'incoming');
  // Removal in Multies reaches the phone; Join again needs no second VPN prompt.
  if (wide) await tap('[data-companion="multies"]'); else await show('multies');
  await tap(`${M} [data-focus-id="rm-bidur-s23"]`); await tap(`${M} [data-action="REMOVE_CONFIRM"]`);
  if (!wide) assert.equal(await evaluate('document.body.dataset.shown'), 'bidur-s23', 'removing this phone did not bring the phone back to the front');
  assert.equal(await text(`${B} .problem-title`), 'This phone was removed from Fintex.');
  await tap(`${B} [data-action="JOIN_AGAIN"]`); await tap(`${B} [data-action="ALLOW"]`);
  assert.equal(await view('bidur-s23'), 'home');
  // Path B from a fresh start: QR in Multies, Open in Mnet, add, OK. Then the code is spent.
  await openDrawer(); await tap('[data-reset]');
  if (!wide) await show('multies');
  await tap(`${M} [data-action="OPEN_ADD"]`); await tap(`${M} .qr-btn`);
  assert.equal(await view('bidur-s23'), 'web-add');
  for (const a of ['OPEN_IN_MNET', 'ADD_PHONE', 'VPN_OK']) await tap(`${B} [data-action="${a}"]`);
  assert.equal(await view('bidur-s23'), 'home');
  assert.equal(await view('multies'), 'dialog-added');
  flows++;
  await permissionJourney(width, wide, B, S, M, onSam);
}

// Share with Sam, leave the phone on Always allow, Sam walks in, Stop, and
// what Multies on a computer may and may not do about it.
async function permissionJourney(width, wide, B, S, M, onSam) {
  const at = `${width}px`;
  if (wide) await jumpTo('home'); else { await show('bidur-s23'); await jumpTo('home'); }
  await tap(`${B} [data-focus-id="dev-bidur-s23"]`);
  assert.equal(await view('bidur-s23'), 'device');
  // Three taps: Share with someone, Sam, Share.
  await tap(`${B} [data-action="SHARE_ACCESS"]`); await tap(`${B} [data-key="pk-person:sam"]`); await tap(`${B} [data-action="GRANT"]`);
  assert.match(await text(`${B} [data-key="gr-person:sam"]`), /View · Ask me/);
  // Always allow, confirmed with the PIN instead of the fingerprint, by keyboard.
  await tap(`${B} [data-focus-id="gr-person:sam"]`); await tap(`${B} [data-action="ALWAYS_FOR"]`); await tap(`${B} [data-action="TURN_ON"]`);
  assert.equal(await evaluate('document.activeElement.id'), 'unlock-h', `${at}: focus did not move to the unlock step`);
  await key('Escape');
  assert.equal(await view('bidur-s23'), 'always', `${at}: Escape did not cancel the unlock step`);
  await tap(`${B} [data-action="TURN_ON"]`); await tap(`${B} [data-action="USE_PIN"]`);
  for (const k of [1, 2, 3, 4]) await tap(`${B} [data-key="k${k}"]`);
  await tap(`${B} [data-action="CAPTURE_START"]`);
  assert.match(await text(`${B} [data-key="gr-person:sam"]`), /Always allow, until midnight/);
  // Sam opens it with nobody answering, and the phone says so with Stop.
  await onSam(async () => {
    if (wide) await tap('[data-companion="sam"]');
    await tap(`${S} [data-focus-id="dev-bidur-s23"]`); await tap(`${S} [data-action="VIEW"]`); await tap(`${S} [data-action="UNLOCK_OK"]`);
    assert.equal(await evaluate(`!!document.querySelector('${S} .vbar')`), true, `${at}: Always allow did not open the picture`);
    assert.equal(await evaluate(`document.querySelector('${S} [data-action="ASK_CONTROL"]').disabled`), true, `${at}: View only offers control`);
  });
  assert.equal(await text(`${B} .banner span`), 'Sam is viewing');
  await tap(`${B} [data-action="STOP"]`);
  assert.equal(await view('bidur-s23'), 'sheet-stopped');
  await tap(`${B} .sheet [data-action="RESUME_ALWAYS"]`); await tap(`${B} [data-action="UNLOCK_OK"]`);
  assert.match(await text(`${B} [data-key="gr-person:sam"]`), /until midnight/);
  // Multies can stop it, and offers no way to turn it on.
  if (wide) await tap('[data-companion="multies"]'); else await show('multies');
  await tap(`${M} [data-focus-id="own-bidur-s23"]`); await tap(`${M} [data-action="STOP_ALWAYS"]`);
  assert.equal(await evaluate(`document.querySelectorAll('${M} [data-action="STOP_ALWAYS"], ${M} [data-action="ALWAYS_FOR"], ${M} [data-action="TURN_ON"]').length`), 0);
  assert.equal(await evaluate(`(() => { const i = document.querySelector('${M} input[name="deviceName"]'); i.value = 'Desk phone'; return true; })()`), true);
  await tap(`${M} [data-action="RENAME_DEVICE"]`);
  assert.equal(await text(`${M} .mx-dialog h2`), 'Desk phone');
  await key('Escape');
  if (!wide) await show('bidur-s23');
  assert.match(await text(`${B} [data-key="gr-person:sam"]`), /View · Ask me/);
  assert.equal(await text(`${B} .bar-title`), 'Desk phone');
  flows++;
}

// Full motion: sheets slide in and out and the page keeps up with quick taps.
async function motionPass(target, base) {
  for (const [w, h, sc] of [[390, 844, 2], [1280, 900, 1]]) {
    await journeys(target, base, w, h, sc, 'no-preference');
    await jumpTo('home');
    const B = '[data-surface="bidur-s23"]';
    await tap(`${B} [data-focus-id="dev-sam-phone"]`);
    if (SHOTS && target === 'source') {
      // Taken straight after the tap, while the sheet is still sliding in.
      const { data } = await send('Page.captureScreenshot', { format: 'png' });
      await writeFile(join(SHOTS, `motion-sheet-opening-${w}.png`), Buffer.from(data, 'base64'));
      shots.push(`motion-sheet-opening-${w}.png`);
    }
    await key('Escape');
    const reopen = await evaluate(`(() => { const b = document.querySelector('${B} [data-focus-id="dev-sam-phone"]'); b.click(); return document.querySelectorAll('${B} .layer:not(.is-leaving) .sheet').length; })()`);
    assert.equal(reopen, 1, `${target} ${w}px: reopening a closing sheet did not leave exactly one live sheet`);
    await tap(`${B} .layer:not(.is-leaving) [data-action="DETAILS"]`);
    assert.equal(await view('bidur-s23'), 'details', `${target} ${w}px: the reopened sheet does not respond`);
    await sleep(500);
    assert.equal(await evaluate('document.querySelectorAll(".is-leaving").length'), 0, `${target} ${w}px: closing layers were left behind`);
    if (target === 'source') { await jumpTo('device-sheet'); await shoot(`motion-sheet-${w}.png`, h); await jumpTo('viewing'); await shoot(`motion-viewing-${w}.png`, h); }
  }
}

// Touch: a finger drags the review button without breaking the next tap, and pulls Home down to refresh.
async function touchPass(target, base) {
  await send('Emulation.setTouchEmulationEnabled', { enabled: true, maxTouchPoints: 5 });
  await load(`${base}?timers=0&theme=light`, 390, 844, 2, 'light');
  const touch = (type, x, y) => send('Input.dispatchTouchEvent', { type, touchPoints: type === 'touchEnd' ? [] : [{ x, y }] });
  // A finger tap's click follows touchend after a short gesture delay.
  const until = async (expr, ms = 1500) => { for (let t = 0; t < ms; t += 50) { if (await evaluate(expr)) return true; await sleep(50); } return evaluate(expr); };
  const centre = sel => evaluate(`(() => { const r = document.querySelector(${JSON.stringify(sel)}).getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2 }; })()`);
  await evaluate('window.mnetPrototype.jump("home")');
  await settle();
  let p = await centre('#review-open');
  await touch('touchStart', p.x, p.y);
  for (let dy = 10; dy <= 160; dy += 10) await touch('touchMove', p.x, p.y - dy);
  await touch('touchEnd');
  await settle();
  assert.equal(await evaluate('document.getElementById("review").open'), false, `${target}: dragging the review button opened the drawer`);
  const moved = await centre('#review-open');
  assert.ok(moved.y < p.y - 100, `${target}: the review button did not follow the finger`);
  // Chrome swallows a tap that lands within a few frames of a drag ending; a person is never that quick.
  await sleep(400);
  await touch('touchStart', moved.x, moved.y); await touch('touchEnd');
  assert.equal(await until('document.getElementById("review").open'), true, `${target}: a tap after a drag did not open the drawer`);
  await evaluate('document.getElementById("review").close()');
  // Pull to refresh with a finger, from the top of the list.
  p = await centre('[data-surface="bidur-s23"] .section');
  await touch('touchStart', p.x, p.y);
  for (let dy = 15; dy <= 240; dy += 15) await touch('touchMove', p.x, p.y + dy);
  await touch('touchEnd');
  assert.equal(await until('!!document.querySelector("#phone-bidur-s23 .ptr.is-on")'), true, `${target}: pulling Home down did not refresh`);
  // A finger tap opens a device sheet.
  p = await centre('[data-surface="bidur-s23"] [data-focus-id="dev-sam-phone"]');
  await touch('touchStart', p.x, p.y); await touch('touchEnd');
  assert.equal(await until('document.getElementById("phone-bidur-s23").dataset.view === "sheet-device"'), true, `${target}: a finger tap did not open the device sheet`);
  await send('Emulation.setTouchEmulationEnabled', { enabled: false });
}

try {
  let target;
  for (let n = 0; n < 50; n++) { const { targetInfos } = await send('Target.getTargets', {}, undefined); target = targetInfos.find(t => t.type === 'page'); if (target) break; await sleep(100); }
  assert.ok(target, 'no Chrome tab');
  session = (await send('Target.attachToTarget', { targetId: target.targetId, flatten: true }, undefined)).sessionId;
  for (const domain of ['Page', 'Runtime', 'Log', 'Network']) await send(`${domain}.enable`);
  // CPU_SLOWDOWN=4 runs the page four times slower, like a busy CI runner.
  if (process.env.CPU_SLOWDOWN) await send('Emulation.setCPUThrottlingRate', { rate: Number(process.env.CPU_SLOWDOWN) });
  if (SHOTS) await mkdir(SHOTS, { recursive: true });
  for (const [name, base, allowed] of [['source', `${origin}/`, u => u.startsWith(origin + '/')], ['single-file', fileUrl, u => u === fileUrl || u.startsWith(fileUrl + '?')]]) {
    requests.length = 0;
    await matrix(name, base);
    assert.deepEqual(failures, [], `${failures.length} screen check failures`);
    if (!ONLY) {
      for (const [w, h, sc] of [[390, 844, 2], [1280, 900, 1]]) await journeys(name, base, w, h, sc);
      await motionPass(name, base);
      await touchPass(name, base);
    }
    // Each phase may only load its own files: loopback for the source, the file itself for the single file.
    const outside = requests.filter(u => !allowed(u) && !u.startsWith('data:') && u !== 'about:blank');
    assert.deepEqual(outside, [], `${name}: requests outside the prototype`);
  }
  // With the clock running, a person who is not on screen answers by themselves.
  if (!ONLY) {
    await load(`${origin}/?theme=light`, 390, 844, 2, 'light');
    await jumpTo('home');
    await tap('[data-surface="bidur-s23"] [data-focus-id="dev-sam-phone"]'); await tap('[data-surface="bidur-s23"] [data-action="VIEW"]');
    let live = false;
    for (let n = 0; n < 80 && !live; n++) { await sleep(100); live = await evaluate('!!document.querySelector("#phone-bidur-s23 .vbar")'); }
    assert.equal(live, true, 'Sam did not answer by himself when off screen');
  }
  assert.deepEqual(errors, [], 'browser errors or policy violations');
  console.log(`PASS in ${Math.round((Date.now() - started) / 1000)} s: ${checked} screen checks (${CATALOG.length} screens and states at 320, 390 and 1280 px in light and dark and at 360, 412, 1024 and 1366 px in light, on the source and the single file), ${drawers} drawer checks, ${flows} tapped journeys (half with full motion), touch drag, tap and pull to refresh, no sideways overflow, 48 px controls, a visible heading on every screen, headings in order, no network words on main screens, no browser errors, no outside requests.${shots.length ? ` ${shots.length} screenshots written.` : ''}`);

} finally {
  try { await Promise.race([send('Browser.close', {}, undefined), sleep(2000)]); } catch {}
  try { if (WIN) chrome.kill(); else process.kill(-chrome.pid, 'SIGKILL'); } catch {}
  server.close();
  await Promise.race([exited, sleep(5000)]);
  await rm(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 }).catch(() => {});
}
