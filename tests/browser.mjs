// What the pages do in a real browser: node --test tests/browser.mjs
//
// It starts ./pixelhop (or PIXELHOP_BIN) with an empty data folder and a stand-in for the AI service, and drives the
// Chrome of this computer (or CHROME, a path). It needs playwright-core; PLAYWRIGHT can name the folder it is in.
import { test, before, after } from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { createServer as createTcp, connect } from 'node:net';
import { spawn, execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { deflateSync } from 'node:zlib';
import { pathToFileURL } from 'node:url';

const { chromium } = await import(process.env.PLAYWRIGHT ? pathToFileURL(join(process.env.PLAYWRIGHT, 'index.mjs')).href : 'playwright-core');
const bin = process.env.PIXELHOP_BIN || './pixelhop';
const pass = 'only-for-this-test';
let browser, server, ai, base, dir, session;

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
  if (member) { // one sign-in for all tests: the server counts them
    if (!session) {
      await p.goto(base + '/login');
      await p.fill('input[name=email]', 'member@example.com'); await p.fill('input[name=password]', pass);
      await Promise.all([p.waitForURL(/dashboard/), p.press('input[name=password]', 'Enter')]);
      session = (await c.cookies()).filter((x) => x.name === 'ph_session');
    } else await c.addCookies(session);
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

// ---------- what a person can see and reach: all pages, light and dark ----------
// seed puts files of every kind in the member's account, once.
let ids;
async function seed(p) {
  return ids ||= await p.evaluate(async (pics) => {
    const out = {}, bytes = (b) => Uint8Array.from(atob(b), (x) => x.charCodeAt(0));
    const send = async (path, body, method = 'POST') => { const r = await (await fetch(path, { method, body: body instanceof FormData ? body : JSON.stringify(body), headers: body instanceof FormData ? {} : { 'Content-Type': 'application/json' } })).json(); if (!r.success) throw new Error(path + ' ' + JSON.stringify(r)); return r.data; };
    for (const [key, name, b, fields] of pics) {
      const f = new FormData(); f.append('file', new Blob([bytes(b)], { type: 'image/png' }), name); for (const k in fields) f.append(k, fields[k]);
      const d = await send('/api/v1/upload', f); out[key] = (d.files ? d.files[0] : d).id;
    }
    await send('/api/v1/images/' + out.tagged, { listed: true, tags: ['holiday', 'sea', 'family', 'summer 2026'] }, 'PATCH');
    await send('/api/v1/images/' + out.adult, { content_warning: 'adult', warning_reason: 'Shows blood' }, 'PATCH');
    out.album = (await send('/api/v1/albums', { title: 'Summer', ids: [out.tagged, out.plain] })).id;
    out.careful = (await send('/api/v1/albums', { title: 'Careful', ids: [out.adult] })).id;
    await send('/api/v1/albums/' + out.careful, { content_warning: 'sensitive', warning_reason: 'Loud colours' }, 'PATCH');
    return out;
  }, [['tagged', 'A holiday picture with quite a long name for one tile.png', { expires: '7d' }, [250, 250, 250]], ['plain', 'dark.png', {}, [5, 5, 9]], ['adult', 'With a warning.png', { expires: '7d' }, [200, 180, 40]]]
    .map(([k, n, f, rgb], i) => [k, n, png(300 + i, 200, { rgb }).toString('base64'), f]));
}
const guestPages = (i) => ['/', '/tools', '/tools/batch', '/docs', '/help', '/legal', '/about', '/features', '/faq', '/contact', '/status', '/changelog', '/login', '/register', '/nothing-here',
  '/' + i.tagged, '/' + i.adult, '/a/' + i.album, '/a/' + i.careful, '/a/' + i.album + '/embed'];
const memberPages = (i) => ['/dashboard', '/dashboard?view=large', '/dashboard?view=details', '/dashboard/albums', '/dashboard/trash', '/settings', '/tools', '/' + i.tagged, '/a/' + i.album, '/a/' + i.album + '/edit'];

// look runs in the page: colours as numbers, what lies behind an element, and the contrast of two colours.
function look() {
  const cv = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
  const rgba = (s) => { cv.clearRect(0, 0, 1, 1); cv.fillStyle = '#000'; cv.fillStyle = s; cv.fillRect(0, 0, 1, 1); const d = cv.getImageData(0, 0, 1, 1).data; return [d[0], d[1], d[2], d[3] / 255]; };
  const over = (a, b) => [0, 1, 2].map((i) => a[i] * a[3] + b[i] * (1 - a[3])).concat(1);
  const lum = (c) => { const f = [0, 1, 2].map((i) => { const v = c[i] / 255; return v <= .03928 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4; }); return .2126 * f[0] + .7152 * f[1] + .0722 * f[2]; };
  const ratio = (a, b) => { const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p); return (x + .05) / (y + .05); };
  // behind: the colour under an element, or null where a picture or a gradient is (no single colour to measure)
  const behind = (e) => {
    const stack = [];
    for (let n = e; n; n = n.parentElement) {
      const cs = getComputedStyle(n), c = rgba(cs.backgroundColor);
      if (cs.backgroundImage !== 'none' && n !== document.body && n !== document.documentElement) return null;
      if (c[3] > 0) stack.push(c); if (c[3] === 1) break;
      if (n !== e && ['absolute', 'fixed'].includes(cs.position) && c[3] < 1 && c[3] > 0) return null;
    }
    let base = rgba(getComputedStyle(document.documentElement).colorScheme.includes('dark') && matchMedia('(prefers-color-scheme: dark)').matches ? '#000' : '#fff');
    while (stack.length) base = over(stack.pop(), base);
    return base;
  };
  const shown = (e) => e.checkVisibility({ visibilityProperty: true, opacityProperty: true }) && e.getClientRects().length > 0;
  const name = (e) => e.tagName.toLowerCase() + (e.id ? '#' + e.id : '') + (typeof e.className === 'string' && e.className ? '.' + e.className.trim().replace(/\s+/g, '.') : '');
  window.look = { rgba, over, ratio, behind, shown, name };
}
const still = '*,*::before,*::after{transition:none!important;animation:none!important;scroll-behavior:auto!important}';

for (const theme of ['light', 'dark']) test('text can be read and links have a name: ' + theme, async (t) => {
  const p = await open(t, '/dashboard', { member: true, colorScheme: theme }); const i = await seed(p); await p.addInitScript(look);
  const g = await open(t, '/', { colorScheme: theme }); await g.addInitScript(look);
  const bad = [];
  for (const [page, paths] of [[g, guestPages(i)], [p, memberPages(i)]]) for (const path of paths) {
    await page.goto(base + path); await page.addStyleTag({ content: still });
    for (const x of await page.evaluate(() => {
      const { rgba, over, ratio, behind, shown, name } = window.look, out = [], walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT), seen = new Set();
      for (let n; (n = walk.nextNode());) {
        const e = n.parentElement; if (!n.data.trim() || seen.has(e) || !shown(e) || e.closest('script,style,noscript,svg,option,[disabled],[aria-hidden=true],.skip')) continue; seen.add(e);
        const cs = getComputedStyle(e), bg = behind(e); if (!bg) continue;
        if (cs.webkitTextFillColor !== cs.color) continue;
        const c = ratio(over(rgba(cs.color), bg), bg), px = parseFloat(cs.fontSize), large = px >= 24 || (px >= 18.66 && +cs.fontWeight >= 700);
        if (c < (large ? 3 : 4.5) - .01) out.push(c.toFixed(2) + ' ' + name(e) + ' "' + n.data.trim().slice(0, 30) + '"');
      }
      for (const a of document.querySelectorAll('a[href],button')) if (shown(a) && !a.closest('[aria-hidden=true]') && !(a.getAttribute('aria-label') || a.innerText.trim() || a.title || a.querySelector('img[alt]:not([alt=""])'))) out.push('no name: ' + a.outerHTML.slice(0, 90));
      for (const b of document.querySelectorAll('[role=button]')) if (b.querySelector('button,a[href],input')) out.push('a button in a button: ' + name(b));
      return out;
    })) bad.push(path + ' ' + x);
  }
  assert.deepEqual([...new Set(bad)], []);
});

for (const [what, options, palette] of [['light', { colorScheme: 'light' }], ['dark', { colorScheme: 'dark' }], ['light, mist', { colorScheme: 'light' }, 'mist'], ['dark, sand', { colorScheme: 'dark' }, 'sand'],
  ['a phone', { colorScheme: 'light', viewport: { width: 375, height: 800 } }], ['colours of the system', { colorScheme: 'light', forcedColors: 'active' }]])
  test('the keyboard shows where it is: ' + what, async (t) => {
    const p = await open(t, '/dashboard', { member: true, ...options }); const i = await seed(p);
    if (palette) await p.context().addCookies([{ name: 'hop_palette', value: palette, url: base }]);
    const g = await open(t, '/', options); const bad = []; let count = 0;
    for (const [page, paths] of [[p, memberPages(i)], ...(palette ? [] : [[g, guestPages(i)]])]) {
      await page.addInitScript(look);
      for (const path of paths) {
        await page.goto(base + path); await page.addStyleTag({ content: still }); await page.keyboard.press('Tab');
        const [n, found] = await page.evaluate(() => {
          const { rgba, over, ratio, behind, shown, name } = window.look, out = []; let n = 0;
          // the ring of e: an outline, or a solid shadow around it; [colour, how far out it reaches]
          const ring = (e, pseudo) => {
            const cs = getComputedStyle(e, pseudo), w = cs.outlineStyle === 'none' ? 0 : parseFloat(cs.outlineWidth);
            if (cs.outlineStyle === 'auto') return ['auto', 2];
            if (w >= 2) return [cs.outlineColor, w + parseFloat(cs.outlineOffset), parseFloat(cs.outlineOffset)];
            const m = /(rgba?\([^)]*\)|color\([^)]*\)|oklch\([^)]*\)) 0px 0px 0px ([2-9])px/.exec(cs.boxShadow); return m ? [m[1], +m[2], 0] : null;
          };
          for (const e of document.querySelectorAll('a[href],button,input,select,textarea,summary,video,[tabindex]:not([tabindex="-1"])')) {
            if (e.disabled || e.tabIndex < 0 || !shown(e)) continue;
            e.focus({ focusVisible: true }); if (document.activeElement !== e) continue; n++;
            const label = e.closest('label'), holder = [e, label, e.nextElementSibling, e.parentElement, e.closest('.tile')].find((x) => x && ring(x)); // an invisible box shows its ring on what stands for it
            if (!holder) { out.push('no ring ' + name(e)); continue; }
            const [colour, reach, offset] = ring(holder); if (colour === 'auto') continue;
            const second = /(rgba?\([^)]*\)) 0px 0px 0px/.exec(getComputedStyle(holder).boxShadow); // a white and a black ring together show on every picture
            const pair = second && second[1] !== colour && ratio(rgba(second[1]), rgba(colour)) >= 3;
            const bg = behind(offset < 0 ? holder : holder.parentElement || holder); if (bg && !pair && ratio(over(rgba(colour), bg), bg) < 3) out.push('weak ring ' + ratio(over(rgba(colour), bg), bg).toFixed(2) + ' ' + name(e));
            holder.scrollIntoView({ block: 'center', inline: 'nearest' }); const r = holder.getBoundingClientRect();
            const need = reach > 0 ? 1.5 : 0;
            if (r.right < 1 || r.left > innerWidth - 1) { out.push('off the screen ' + name(e)); continue; }
            for (let q = holder.parentElement; q && q !== document.body; q = q.parentElement) {
              const cs = getComputedStyle(q); if (cs.overflowX === 'visible' && cs.overflowY === 'visible') continue;
              const b = q.getBoundingClientRect(), cut = [cs.overflowX !== 'visible' && b.left + q.clientLeft > r.left - need && q.scrollLeft < 1, cs.overflowX !== 'visible' && q.scrollWidth <= q.clientWidth && b.left + q.clientLeft + q.clientWidth < r.right + need,
                cs.overflowY !== 'visible' && b.top + q.clientTop > r.top - need && q.scrollTop < 1, cs.overflowY !== 'visible' && q.scrollHeight <= q.clientHeight && b.top + q.clientTop + q.clientHeight < r.bottom + need].filter(Boolean).length;
              if (cut > 1) { out.push('ring cut off by ' + name(q) + ' on ' + name(e)); break; }
              if (cs.position === 'fixed') break;
            }
          }
          return [n, out];
        });
        count += n; for (const x of new Set(found)) bad.push(path.replace(/[A-Za-z0-9-]{6,}$/, '…') + ' ' + x);
      }
    }
    assert.ok(count > 200, 'only ' + count + ' elements'); assert.deepEqual([...new Set(bad)], []);
  });

test('names and badges do not lie on each other in My files', async (t) => {
  const p = await open(t, '/dashboard', { member: true }); await seed(p);
  for (const width of [1280, 375]) for (const view of ['', '?view=large', '?view=small']) {
    await p.setViewportSize({ width, height: 800 }); await p.goto(base + '/dashboard' + view); await p.locator('.tile').first().waitFor();
    assert.deepEqual(await p.evaluate(() => {
      const out = [], box = (e) => e.getBoundingClientRect();
      for (const tile of document.querySelectorAll('.tile')) {
        const parts = [...tile.querySelectorAll('.badge,.cap > span,.cap > small,.tick,.tile-tags')].filter((e) => e.checkVisibility() && box(e).width && !e.querySelector('.badge'));
        parts.forEach((a, i) => parts.slice(i + 1).forEach((b) => { const x = box(a), y = box(b); if (Math.min(x.right, y.right) - Math.max(x.left, y.left) > 1 && Math.min(x.bottom, y.bottom) - Math.max(x.top, y.top) > 1) out.push(a.className + ' "' + a.innerText + '" on ' + (b.className || b.tagName) + ' "' + b.innerText + '"'); }));
      }
      return out;
    }), [], width + ' ' + view);
  }
});

test('the studio fits on a laptop, signed in', async (t) => {
  const p = await open(t, '/tools', { member: true, viewport: { width: 1280, height: 800 } });
  await p.setInputFiles('#st-file', file('first.png', png(300, 200)));
  await p.waitForFunction(() => document.querySelector('#st-canvas').width === 300);
  const box = (sel) => p.locator(sel).first().boundingBox();
  assert.ok((await box('#st-canvas')).y < 700, 'the picture is below the edge of the screen');
  await p.mouse.wheel(0, 400); await p.waitForTimeout(200);
  const list = await box('.tool-list'), pic = await box('#st-canvas');
  assert.ok(list.y + list.height <= pic.y + 1 || list.x + list.width <= pic.x + 1 || pic.x + pic.width <= list.x + 1 || pic.y + pic.height <= list.y + 1, 'the tools lie on the picture');
});

test('no page slides sideways on a narrow phone, in any language', async (t) => {
  const p = await open(t, '/dashboard', { member: true, viewport: { width: 360, height: 740 } }), bad = [];
  const i = await seed(p);
  const paths = ['/dashboard', '/dashboard/albums', '/dashboard/trash', '/settings', '/tools', '/tools/batch', '/' + i.tagged, '/a/' + i.album, '/a/' + i.album + '/edit', '/a/' + i.album + '/edit?tab=files', '/a/' + i.album + '/edit?tab=add'];
  for (const lang of ['fr', 'ru', 'de', 'id', 'es', 'pt-BR', 'ja']) for (const path of paths) {
    await p.goto(base + path + (path.includes('?') ? '&' : '?') + 'lang=' + lang);
    const over = await p.evaluate(() => {
      const w = document.documentElement.clientWidth;
      if (document.documentElement.scrollWidth <= w) return null;
      return [...document.querySelectorAll('main *')].filter((e) => e.getBoundingClientRect().right > w + 1).slice(0, 3).map((e) => e.tagName + '.' + e.className + ' ' + Math.round(e.getBoundingClientRect().right)).join(', ') || 'by ' + (document.documentElement.scrollWidth - w);
    });
    if (over) bad.push(lang + ' ' + path + ': ' + over);
  }
  assert.deepEqual(bad, []);
});

// ---------- the same thing open twice ----------
test('a second tab does not undo what the first one saved', async (t) => {
  const p = await open(t, '/dashboard', { member: true }), i = await seed(p), q = await p.context().newPage();
  const read = (path) => p.evaluate(async (u) => (await (await fetch(u)).json()).data, path);
  const save = async (page) => { await page.click('#ae-save'); await page.waitForSelector('.toast'); await page.evaluate(() => document.querySelectorAll('.toast').forEach((x) => x.remove())); };
  const edit = '/a/' + i.album + '/edit';
  await p.goto(base + edit); await q.goto(base + edit);
  await p.fill('#ae-title', 'Title of the first tab'); await save(p);
  await q.fill('#ae-desc', 'Text of the second tab'); await save(q);
  let al = await read('/api/v1/albums/' + i.album);
  assert.deepEqual([al.title, al.description], ['Title of the first tab', 'Text of the second tab']);

  // the same field: ask first
  const asked = []; let answer = false;
  q.on('dialog', (d) => { asked.push(d.message()); return answer ? d.accept() : d.dismiss(); });
  await q.fill('#ae-title', 'Title of the second tab');
  await q.click('#ae-save'); await q.waitForTimeout(500);
  assert.equal(asked.length, 1); assert.match(asked[0], /changed somewhere else/);
  assert.equal((await read('/api/v1/albums/' + i.album)).title, 'Title of the first tab');
  answer = true; await save(q);
  assert.equal((await read('/api/v1/albums/' + i.album)).title, 'Title of the second tab');
  await q.fill('#ae-title', 'Summer'); await save(q); assert.equal(asked.length, 2, 'asks again after its own save');

  // a file made private in one tab stays private when the other one saves a title
  await p.goto(base + '/' + i.plain); await q.goto(base + '/' + i.plain);
  const change = async (page, f) => { await page.click('[data-open-dialog="#edit-image"]'); await f(page); await Promise.all([page.waitForNavigation(), page.click('#edit-form button[value=save]')]); };
  await change(p, (x) => x.check('#edit-form [name=vis][value=private]'));
  await change(q, (x) => x.fill('#e-title', 'A new title'));
  const im = await read('/api/v1/images/' + i.plain);
  assert.deepEqual([im.title, im.private], ['A new title', true]);
  await change(q, (x) => x.check('#edit-form [name=vis][value=unlisted]'));
});

// ---------- signing out, and no connection ----------
// keep: the browser may keep a page in memory for Back, as it does for people (off by default in tests).
async function backForward(t) {
  const b = await chromium.launch({ ...(process.env.CHROME ? { executablePath: process.env.CHROME } : { channel: 'chrome' }),
    ignoreDefaultArgs: ['--disable-back-forward-cache'], args: ['--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost', '--enable-features=BackForwardCache,CacheControlNoStoreEnterBackForwardCache'] });
  t.after(() => b.close()); return b;
}
async function signIn(p) {
  await p.goto(base + '/login');
  await p.fill('input[name=email]', 'member@example.com'); await p.fill('input[name=password]', pass);
  await Promise.all([p.waitForURL(/dashboard/), p.press('input[name=password]', 'Enter')]);
}
const signOut = async (p) => { await p.locator('#menu > button').click(); await Promise.all([p.waitForURL(base + '/'), p.locator('#menu form[action="/logout"] button').click()]); };
const upload = async (p, name, w) => { await p.setInputFiles('#file', file(name, png(w, 30))); await p.locator('#uploads .link input').first().waitFor(); };

test('after signing out nothing of the account stays: Back, other tabs, the list on this device', async (t) => {
  const c = await (await backForward(t)).newContext({ serviceWorkers: 'block' }), p = await c.newPage();
  await p.goto(base + '/'); await upload(p, 'made as a guest.png', 41);
  await signIn(p); await p.goto(base + '/dashboard'); await upload(p, 'made as a member.png', 42);
  const settings = await c.newPage(), studio = await c.newPage(), offline = await c.newPage();
  await settings.goto(base + '/settings'); await offline.goto(base + '/dashboard/albums');
  await studio.goto(base + '/tools'); await studio.setInputFiles('#st-file', file('open.png', png(77, 30)));
  await studio.waitForFunction(() => document.querySelector('#st-canvas').width === 77);

  // no answer is not a sign-out
  await settings.route('**/api/v1/me', (r) => r.abort());
  await settings.evaluate(() => dispatchEvent(new Event('focus'))); await settings.waitForTimeout(400);
  assert.match(settings.url(), /settings/); await settings.unroute('**/api/v1/me');

  await p.goto(base + '/dashboard'); await signOut(p);
  const names = async () => { if (await p.locator('#device-history-wrap').isVisible()) await p.locator('#device-history-wrap').evaluate((d) => { d.querySelectorAll('details').forEach((x) => { x.open = true; }); }); return p.locator('#device-history .cap span').allTextContents(); };
  assert.deepEqual(await names(), ['made as a guest'], 'the list on this device');
  await p.goBack(); await p.waitForTimeout(500);
  assert.equal(await p.locator('text=made as a member').count(), 0, 'Back shows My files'); assert.equal(new URL(p.url()).pathname, '/login');

  await settings.evaluate(() => dispatchEvent(new Event('focus'))); await settings.waitForURL(/login/);
  await studio.evaluate(() => dispatchEvent(new Event('focus')));
  await studio.waitForFunction(() => !document.querySelector('#menu .who'));
  assert.equal(await size(studio), '77x30', 'the open picture is lost');

  // as when Back brings the page out of the browser's memory, and there is no connection to ask
  await c.setOffline(true);
  await offline.evaluate(() => { dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true })); dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true })); });
  await offline.waitForTimeout(600);
  assert.equal(await offline.evaluate(() => { const m = document.querySelector('#main'); return !!m && m.checkVisibility({ visibilityProperty: true }) && !!document.querySelector('.shell'); }).catch(() => false), false, 'Back without a connection shows a page of the account');
});

test('without a connection, or on one that hangs, the installed app says so and gets back', async (t) => {
  // a way to the server that can hang, as a phone does at the edge of its network
  const open_ = new Set(); let hang = false;
  const way = createTcp((a) => {
    if (hang) { open_.add(a); a.on('error', () => {}); return; }
    const b = connect(+new URL(base).port, '127.0.0.1'); open_.add(a).add(b); a.pipe(b); b.pipe(a); for (const s of [a, b]) s.on('error', () => {});
  });
  await new Promise((ok) => way.listen(0, '127.0.0.1', ok));
  const cut = () => { open_.forEach((s) => s.destroy()); open_.clear(); };
  t.after(() => { cut(); way.close(); });
  const here = 'http://localhost:' + way.address().port, c = await browser.newContext({ locale: 'de-DE' }); t.after(() => c.close());
  await c.addCookies([{ name: 'hop_lang', value: 'de', url: here }]);
  const p = await c.newPage(); await p.goto(here + '/tools');
  await p.evaluate(async () => { await navigator.serviceWorker.register('/sw.js'); await navigator.serviceWorker.ready; }); // the page does this itself, on https
  await p.waitForFunction(() => navigator.serviceWorker.controller);
  await p.reload(); assert.ok(await p.locator('#st-box').isVisible(), 'pages open as before');

  await c.setOffline(true); await p.goto(here + '/dashboard');
  assert.match(await p.locator('main').innerText(), /Keine Verbindung[^]*Prüfe deine Verbindung/);
  await c.setOffline(false); await p.goto(here + '/tools');

  hang = true; cut(); const at = Date.now();
  await p.goto(here + '/help', { waitUntil: 'commit' });
  assert.match(await p.locator('main').innerText(), /Keine Verbindung/); assert.ok(Date.now() - at < 8000, 'it took ' + (Date.now() - at) + ' ms');
  // "Try again" waits longer than the first time, for a connection that is only slow
  let shown = 0; p.on('framenavigated', () => { shown++; });
  await p.getByRole('link', { name: 'Erneut versuchen' }).click({ noWaitAfter: true });
  await new Promise((ok) => setTimeout(ok, 5500)); assert.equal(shown, 0, 'it gave up again after 4 seconds');
  hang = false; cut(); while (!shown) await new Promise((ok) => setTimeout(ok, 50));
  await p.goto(here + '/help'); assert.ok(await p.locator('#nav').isVisible());
});
