// Headless Chromium over the DevTools protocol: load a page, wait for its
// fonts, measure every tagged element, and take a PNG screenshot.
import { spawn } from 'node:child_process';
import { existsSync, readdirSync, mkdtempSync, rmSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir, homedir } from 'node:os';

export function findChrome() {
  if (process.env.CHROME) return process.env.CHROME;
  const base = join(homedir(), '.cache', 'ms-playwright');
  if (existsSync(base)) {
    const dirs = readdirSync(base).filter(d => d.startsWith('chromium_headless_shell-')).sort().reverse();
    for (const d of dirs) { const p = join(base, d, 'chrome-headless-shell-linux64', 'chrome-headless-shell'); if (existsSync(p)) return p; }
  }
  for (const p of ['/usr/bin/chromium', '/usr/bin/chromium-browser', '/usr/bin/google-chrome']) if (existsSync(p)) return p;
  throw new Error('No Chromium found: set CHROME to a chrome-headless-shell or Chromium binary');
}

export async function browser() {
  const bin = findChrome();
  const prof = mkdtempSync(join(tmpdir(), 'diagrams-chrome-'));
  const port = 9700 + Math.floor(Math.random() * 200);
  const proc = spawn(bin, [`--remote-debugging-port=${port}`, '--no-sandbox', '--headless', '--hide-scrollbars',
    '--allow-file-access-from-files', '--font-render-hinting=none', `--user-data-dir=${prof}`, 'about:blank'], { stdio: 'ignore' });
  let list;
  for (let i = 0; i < 80 && !list; i++) { try { list = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json(); } catch { await new Promise(r => setTimeout(r, 150)); } }
  if (!list) throw new Error('Chromium did not start');
  const ws = new WebSocket(list.find(t => t.type === 'page').webSocketDebuggerUrl);
  await new Promise((r, j) => { ws.addEventListener('open', r); ws.addEventListener('error', j); });
  let id = 0; const pend = new Map();
  ws.addEventListener('message', m => { const d = JSON.parse(m.data); if (d.id && pend.has(d.id)) { pend.get(d.id)(d); pend.delete(d.id); } });
  const send = (method, params = {}) => new Promise((r, j) => { const i = ++id; pend.set(i, d => d.error ? j(new Error(`${method}: ${d.error.message}`)) : r(d.result)); ws.send(JSON.stringify({ id: i, method, params })); });
  await send('Page.enable'); await send('Runtime.enable');
  const evaluate = async expr => { const r = await send('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true }); if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text); return r.result.value; };
  return {
    async load(url, W, H, scale) {
      await send('Emulation.setDeviceMetricsOverride', { width: W, height: H, deviceScaleFactor: scale, mobile: false });
      await send('Page.navigate', { url });
      for (let i = 0; i < 100; i++) { if (await evaluate('document.readyState') === 'complete') break; await new Promise(r => setTimeout(r, 100)); }
      const fonts = await evaluate(`document.fonts.ready.then(() => Promise.all(['700 20px Montserrat','600 14px Montserrat','400 12px "Open Sans"','600 12px "Open Sans"','500 11.5px "Roboto Mono"'].map(f => document.fonts.load(f)))).then(() => ['700 20px Montserrat','400 12px "Open Sans"','500 11.5px "Roboto Mono"'].map(f => document.fonts.check(f)))`);
      if (!fonts.every(Boolean)) throw new Error('The diagram fonts did not load (Montserrat, Open Sans, Roboto Mono from Google Fonts)');
    },
    measure: () => evaluate(`(() => { const o = {}; for (const n of document.querySelectorAll('[data-e]')) { const b = n.getBBox(); o[n.dataset.e] = { x: b.x, y: b.y, w: b.width, h: b.height, t: n.textContent.slice(0, 60) }; } return o; })()`),
    async png(W, H) { const r = await send('Page.captureScreenshot', { format: 'png', clip: { x: 0, y: 0, width: W, height: H, scale: 1 } }); return Buffer.from(r.data, 'base64'); },
    close() { try { ws.close(); } catch { } proc.kill(); try { rmSync(prof, { recursive: true, force: true }); } catch { } },
  };
}
