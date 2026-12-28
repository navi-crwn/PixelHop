// What the pages do in a real browser: node --test tests/browser.mjs
//
// It starts ./pixelhop (or PIXELHOP_BIN) with an empty data folder and a stand-in for the AI service, and drives the
// Chrome of this computer (or CHROME, a path). It needs playwright-core; PLAYWRIGHT can name the folder it is in.
import { test, before, after } from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { spawn, execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { deflateSync } from 'node:zlib';
import { pathToFileURL } from 'node:url';

const { chromium } = await import(process.env.PLAYWRIGHT ? pathToFileURL(join(process.env.PLAYWRIGHT, 'index.mjs')).href : 'playwright-core');
const bin = process.env.PIXELHOP_BIN || './pixelhop';
const pass = 'only-for-this-test';
let browser, server, ai, base, dir;

// png is a picture of one colour, or of noise, which can't be made small.
function png(w, h, { noise = false, rgb = [40, 120, 200] } = {}) {
  const row = w * 3 + 1, raw = Buffer.alloc(row * h);
  for (let i = 0; i < raw.length; i++) raw[i] = i % row === 0 ? 0 : noise ? Math.random() * 256 : rgb[(i % row - 1) % 3];
  const crc = (b) => { let c = ~0; for (const x of b) { c ^= x; for (let k = 0; k < 8; k++) c = c & 1 ? c >>> 1 ^ 0xEDB88320 : c >>> 1; } return ~c >>> 0; };
  const chunk = (name, data) => {
    const b = Buffer.concat([Buffer.alloc(4), Buffer.from(name), data, Buffer.alloc(4)]);
    b.writeUInt32BE(data.length, 0); b.writeUInt32BE(crc(b.subarray(4, -4)), b.length - 4); return b;
  };
  const head = Buffer.alloc(13); head.writeUInt32BE(w, 0); head.writeUInt32BE(h, 4); head[8] = 8; head[9] = 2;
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk('IHDR', head), chunk('IDAT', deflateSync(raw)), chunk('IEND', Buffer.alloc(0))]);
}
const file = (name, buffer, mimeType = 'image/png') => ({ name, mimeType, buffer });

before(async () => {
  dir = mkdtempSync(join(tmpdir(), 'pixelhop-browser-'));
  ai = createServer((req, res) => {
    ai.calls++;
    req.resume().on('end', async () => { await ai.hold; res.setHeader('Content-Type', 'image/png'); res.end(png(33, 22, { rgb: [200, 30, 30] })); });
  });
  ai.calls = 0;
  await new Promise((ok) => ai.listen(0, '127.0.0.1', ok));
  const probe = createServer(); await new Promise((ok) => probe.listen(0, '127.0.0.1', ok));
  const port = probe.address().port; await new Promise((ok) => probe.close(ok));
  base = 'http://localhost:' + port;
  const env = { PATH: process.env.PATH, HOME: dir, PIXELHOP_DATA: join(dir, 'data'), PIXELHOP_ADDR: '127.0.0.1:' + port, PIXELHOP_BASE_URL: base,
    PIXELHOP_MIN_FREE_MB: '1', PIXELHOP_MIN_FREE_PERCENT: '0', PIXELHOP_MAX_UPLOAD_MB: '2', PIXELHOP_UPLOADS_PER_MINUTE: '1000',
    PIXELHOP_REMBG_URL: 'http://127.0.0.1:' + ai.address().port, PIXELHOP_PASSWORD: pass };
  execFileSync(bin, ['user', 'add', 'member@example.com'], { env });
  server = spawn(bin, [], { env, stdio: ['ignore', 'ignore', process.env.VERBOSE ? 'inherit' : 'ignore'] });
  for (let i = 0; ; i++) {
    try { if ((await fetch(base + '/healthz')).ok) break; } catch { if (i > 100) throw new Error('the server did not start'); }
    await new Promise((ok) => setTimeout(ok, 100));
  }
  browser = await chromium.launch({ ...(process.env.CHROME ? { executablePath: process.env.CHROME } : { channel: 'chrome' }),
    args: ['--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost'] }); // no other host is asked
});
after(async () => {
  await browser?.close(); server?.kill(); ai?.closeAllConnections(); ai?.close(); rmSync(dir, { recursive: true, force: true });
});

// open gives a page of a fresh browser, signed in or not. A script error on any page fails the test.
async function open(t, path, { member = false, lang = '', ...options } = {}) {
  const c = await browser.newContext({ reducedMotion: 'reduce', serviceWorkers: 'block', ...options });
  const errors = [];
  t.after(async () => { await c.close(); assert.deepEqual(errors, []); });
  if (lang) await c.addCookies([{ name: 'hop_lang', value: lang, url: base }]);
  const p = await c.newPage();
  p.on('pageerror', (e) => errors.push(e.message));
  if (member) {
    await p.goto(base + '/login');
    await p.fill('input[name=email]', 'member@example.com'); await p.fill('input[name=password]', pass);
    await Promise.all([p.waitForURL(/dashboard/), p.press('input[name=password]', 'Enter')]);
  }
  await p.goto(base + path);
  return p;
}
const texts = (p, sel) => p.locator(sel).allInnerTexts();

test('two files with one name: the refused one is marked, the other keeps its link', async (t) => {
  const p = await open(t, '/');
  const broken = Buffer.concat([png(20, 20).subarray(0, 40), Buffer.from('damaged')]);
  await p.setInputFiles('#file', [file('image.png', broken), file('image.png', png(21, 20))]);
  await p.locator('#uploads .up.err').waitFor(); await p.locator('#uploads .link input').waitFor();
  assert.equal(await p.locator('#uploads .up').count(), 2);
  assert.equal(await p.locator('#uploads .up.err').count(), 1);
  assert.match(await p.locator('#uploads .link input').inputValue(), /^http:\/\/localhost/);
  assert.equal(await p.locator('#up-global').isVisible(), false);
});

test('the upload bar ends when every file is refused', async (t) => {
  const p = await open(t, '/');
  await p.setInputFiles('#file', [file('a.png', Buffer.from('no picture')), file('b.png', Buffer.from('none either'))]);
  await p.locator('#uploads .up.err').nth(1).waitFor();
  assert.equal(await p.locator('#up-global').isVisible(), false);
});

test('batch says which pictures were refused', async (t) => {
  const p = await open(t, '/tools/batch', { member: true });
  await p.setInputFiles('#b-file', [file('one.png', png(30, 20)), file('huge.png', png(1100, 900, { noise: true })), file('two.png', png(31, 20))]);
  await p.click('#b-upload');
  await p.locator('#b-result').waitFor();
  const state = await texts(p, '#b-list .state');
  assert.deepEqual([state[0], state[2]], ['Uploaded', 'Uploaded']);
  assert.match(state[1], /larger than 2 MB/);
  assert.match(await p.locator('#toasts').innerText(), /Not uploaded: 1 of 3/);
});

test('batch says that it left pictures out', async (t) => {
  const p = await open(t, '/tools/batch');
  const one = png(4, 4);
  await p.setInputFiles('#b-file', Array.from({ length: 203 }, (_, i) => file(i + '.png', one)));
  assert.match(await p.locator('#toasts').innerText(), /up to 200 images at once\. Left out: 3/);
  assert.equal(await p.locator('#b-list .up').count(), 200);
});

const size = (p) => p.evaluate(() => { const c = document.querySelector('#st-canvas'); return c.width + 'x' + c.height; });

test('the studio does not put an old picture back', async (t) => {
  const p = await open(t, '/tools#rembg', { member: true });
  await p.setInputFiles('#st-file', file('first.png', png(60, 40)));
  let release; ai.hold = new Promise((ok) => { release = ok; }); ai.calls = 0;
  const go = p.locator('#st-tool .btn.primary');
  await go.click();
  assert.equal(await go.isDisabled(), true, 'a second click would use up another of the day\'s uses');
  await p.locator('#st-busy').waitFor();
  await p.setInputFiles('#st-file', file('second.png', png(80, 50)));
  await p.waitForFunction(() => document.querySelector('#st-canvas').width === 80);
  release(); await p.waitForTimeout(500);
  assert.equal(await size(p), '80x50');
  assert.match(await p.locator('#toasts').innerText(), /The picture changed while/);
  assert.equal(await p.locator('#st-busy').isVisible(), false);
  assert.ok(ai.calls <= 1);
  await go.click(); // and the tool works for the new one
  await p.waitForFunction(() => document.querySelector('#st-canvas').width === 33);
});

test('the studio says in the language of the page that there is no connection', async (t) => {
  const p = await open(t, '/tools#rembg', { member: true, lang: 'de' });
  await p.setInputFiles('#st-file', file('first.png', png(60, 40)));
  await p.route('**/api/v1/tools/**', (r) => r.abort());
  await p.locator('#st-tool .btn.primary').click();
  await p.locator('#toasts .toast').waitFor();
  assert.match(await p.locator('#toasts').innerText(), /Netzwerkfehler/);
  assert.equal(await size(p), '60x40');
});

test('a PNG that is only cropped stays a PNG, and the crop works without a mouse', async (t) => {
  const p = await open(t, '/tools');
  await p.setInputFiles('#st-file', file('first.png', png(200, 100)));
  await p.locator('.tool-list [data-tool=crop]').click();
  const set = async (name, v) => { const f = p.getByLabel(name, { exact: true }); await f.fill(String(v)); await f.press('Tab'); };
  await set('From the left', 10); await set('From the top', 5); await set('Width', 120); await set('Height', 60);
  await p.locator('#st-tool .btn.primary').click();
  assert.equal(await size(p), '120x60');
  await p.waitForFunction(() => /120 × 60 · PNG/.test(document.querySelector('#st-info').textContent));
  await p.locator('.tool-list [data-tool=redact]').click();
  await p.locator('#st-tool summary').click();
  await set('Width', 50); await p.getByRole('button', { name: 'Hide this part' }).click();
  assert.equal(await p.locator('#st-undo').isDisabled(), false);
});
