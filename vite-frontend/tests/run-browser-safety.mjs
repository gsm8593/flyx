// Disposable rendered regression runner with loopback Vite and mock transport.
// CDP filtering is not an OS-level network sandbox. Node >= 22 required.
import { spawn } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { createServer } from 'vite';
import react from '@vitejs/plugin-react';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
// Explicit independent manifest: fixture return values are untrusted reports, not
// proof that their assertions executed. Keep the expected count separate too.
const contexts = ['account', 'panel'];
const kernelKinds = ['install', 'remove', 'control'];
const cases = {
  context: [
    'stale 401 after account switch', 'stale 401 after A-B-A',
    'stale HTTP 401 after panel A-B-A', 'monitor editor, detail and delayed data invalidated on A-B-A',
    'same-account session reset invalidates monitor', 'panel A-B-A invalidates monitor detail and editor',
    'valid monitor form submits in current context',
  ],
  kernel: [
    'delayed kernel list ignored after panel switch',
    ...contexts.flatMap(c => kernelKinds.map(k => `${k} invalidated by ${c} A-B-A`)),
    ...kernelKinds.flatMap(k => [`${k} delayed response ignored`, `${k} blocks conflicts until independent verification is confirmed`]),
  ],
  transition: ['valid actual inbound handoff and install', ...contexts.map(c => `inbound stale click and route rejected after ${c} A-B-A`), 'missing route origin rejected'],
  mutations: [
    'current toggle, split and import dispatch',
    ...contexts.flatMap(c => [
      ...['toggle', 'delete', 'reset', 'regenerate', 'split', 'tags', 'import', 'batch toggle', 'batch delete'].map(k => `${k}: ${c} A-B-A stale event blocked`),
      `late delete completion ignored after ${c} A-B-A`, `delayed recovery blocked after ${c} A-B-A`,
    ]),
  ],
  reverse: ['fresh reverse route filters intended server', ...contexts.map(c => `${c} A-B-A stale click and route rejected`), 'unmarked route rejected'],
  relay: [
    'valid rule create', 'current rule delete', 'current tunnel delete',
    ...contexts.flatMap(c => [...['rule create', 'rule delete', 'tunnel delete'].map(k => `${k}: ${c} A-B-A`), `late delete: ${c}`, `recovery: ${c}`, `late tunnel: ${c}`]),
  ],
  route: ['fresh node-to-relay handoff', ...contexts.map(c => `${c} A-B-A stale click and route rejected`)],
};
const suites = [
  ['context', '/tests/context-safety.html', 'runContextSafetyTests', 7, cases.context],
  ['node hub', '/tests/context-safety.html?hub', 'runNodeHubSafetyTest', 1, 'real node hub monitor and editor invalidated across A-B-A'],
  ['kernel context', '/tests/context-safety.html?hub', 'runKernelSafetyTests', 13, cases.kernel],
  ['inbound transition', '/tests/context-safety.html?transition', 'runInboundTransitionTests', 4, cases.transition],
  ['inbound mutations', '/tests/context-safety.html?transition', 'runInboundMutationTests', 23, cases.mutations],
  ['inbound reverse', '/tests/context-safety.html?transition', 'runInboundReverseTests', 4, cases.reverse],
  ['relay context', '/tests/context-safety.html?transition', 'runRelayContextTests', 15, cases.relay],
  ['relay route', '/tests/context-safety.html?transition', 'runRelayRouteTests', 3, cases.route],
  ['tunnel monitor', '/tests/tunnel-monitor-safety.html', 'runTunnelMonitorSafetyTests', 1, 'PASS: stale list/detail A-B-A errors suppressed, current error toast shown, entropy failure closed and recovered'],
  ['kernel pending reload', '/tests/kernel-pending.html', null, 1, 'rendered duplicate, navigation/remount, account/panel A-B-A, timeout-like outcome, verification, acceptance and reload: PASS'],
];
function validateResult(name, count, expected, result) {
  const values = Array.isArray(result) ? result : [result];
  if (values.some(value => typeof value === 'string' && /\b(?:skip(?:ped)?|todo)\b/i.test(value))) {
    throw Error(`${name}: skip/todo result rejected: ${JSON.stringify(result)}`);
  }
  if (Array.isArray(expected)) {
    if (expected.length !== count || new Set(expected).size !== count) throw Error(`${name}: invalid suite manifest`);
    if (!Array.isArray(result) || result.length !== count || result.some((value, i) => value !== expected[i])) {
      throw Error(`${name}: expected ${count} exact ordered case names, got ${JSON.stringify(result)}`);
    }
  } else if (count !== 1 || result !== expected) {
    throw Error(`${name}: unexpected success result ${JSON.stringify(result)}`);
  }
}
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
let activeChild, interrupted;
for (const signal of ['SIGINT', 'SIGTERM']) process.on(signal, () => {
  interrupted = signal;
  if (activeChild?.pid) { try { process.kill(-activeChild.pid, 'SIGTERM'); } catch (e) { if (e.code !== 'ESRCH') console.error(e); } }
});
function deadline(promise, ms, label) {
  let timer;
  return Promise.race([promise, new Promise((_, reject) => { timer = setTimeout(() => reject(Error(`${label} timed out`)), ms); })]).finally(() => clearTimeout(timer));
}
class CDP {
  constructor(ws) {
    this.ws = ws; this.id = 0; this.pending = new Map(); this.listeners = new Map();
    ws.addEventListener('message', ({ data }) => {
      const m = JSON.parse(data);
      if (m.id) {
        const p = this.pending.get(m.id);
        if (p) { this.pending.delete(m.id); m.error ? p.reject(Error(JSON.stringify(m.error))) : p.resolve(m.result); }
      } else for (const fn of this.listeners.get(m.method) || []) fn(m.params);
    });
    ws.addEventListener('close', () => { for (const p of this.pending.values()) p.reject(Error('browser connection closed')); this.pending.clear(); });
  }
  on(method, fn) { this.listeners.set(method, [...(this.listeners.get(method) || []), fn]); }
  call(method, params = {}) {
    const id = ++this.id;
    return deadline(new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
    }), method === 'Runtime.evaluate' && params.awaitPromise ? 180000 : 15000, method).finally(() => this.pending.delete(id));
  }
}
async function waitUntil(fn, timeout, label) {
  const end = Date.now() + timeout;
  while (Date.now() < end) { const value = await fn(); if (value) return value; await sleep(100); }
  throw Error(`${label} timed out`);
}
async function runSuite(serverOrigin, suite) {
  const [name, route, entry, count, expected] = suite;
  const profile = await mkdtemp(path.join(tmpdir(), 'flyx-browser-safety-'));
  let child, ws;
  try {
    const args = ['--headless=new', '--disable-gpu', '--disable-background-networking', '--disable-component-update', '--disable-default-apps', '--disable-sync', '--no-first-run', '--no-default-browser-check', '--no-proxy-server', '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1', '--remote-debugging-address=127.0.0.1', '--remote-debugging-port=0', `--user-data-dir=${profile}`, 'about:blank'];
    // Root cannot use the Linux Chromium sandbox. Never disable it for normal users.
    if (process.getuid?.() === 0) args.unshift('--no-sandbox');
    activeChild = child = spawn(process.env.CHROME_BIN || 'google-chrome', args, { detached: true, stdio: ['ignore', 'ignore', 'pipe'] });
    let stderr = ''; child.stderr.on('data', data => { stderr = (stderr + data).slice(-4000); });
    let exited; child.on('error', e => { exited = e.message; }); child.on('exit', code => { exited = `exit ${code}`; });
    const port = await waitUntil(async () => {
      if (exited) throw Error(`Chrome failed: ${exited}\n${stderr}`);
      try { return (await readFile(path.join(profile, 'DevToolsActivePort'), 'utf8')).split('\n')[0]; } catch { return null; }
    }, 20000, 'Chrome startup');
    const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
    const target = targets.find(t => t.type === 'page');
    if (!target?.webSocketDebuggerUrl) throw Error('Chrome page target missing');
    ws = new WebSocket(target.webSocketDebuggerUrl);
    await deadline(new Promise((resolve, reject) => { ws.addEventListener('open', resolve, { once: true }); ws.addEventListener('error', reject, { once: true }); }), 10000, 'CDP connect');
    const cdp = new CDP(ws); const blocked = []; const errors = [];
    cdp.on('Fetch.requestPaused', ({ requestId, request }) => {
      let allowed = false;
      try { allowed = new URL(request.url).origin === serverOrigin; } catch {}
      if (!allowed) blocked.push(request.url);
      cdp.call(allowed ? 'Fetch.continueRequest' : 'Fetch.failRequest', allowed ? { requestId } : { requestId, errorReason: 'BlockedByClient' }).catch(e => errors.push(String(e)));
    });
    cdp.on('Runtime.exceptionThrown', p => errors.push(p.exceptionDetails.exception?.description || p.exceptionDetails.text));
    cdp.on('Network.responseReceived', p => { if (p.response.status >= 400) errors.push(`HTTP ${p.response.status} ${p.response.url}`); });
    await cdp.call('Page.enable'); await cdp.call('Runtime.enable'); await cdp.call('Network.enable');
    await cdp.call('Fetch.enable', { patterns: [{ urlPattern: '*', requestStage: 'Request' }] });
    // Reject WebSockets before network creation. Fixtures that need sockets replace it with a mock.
    await cdp.call('Page.addScriptToEvaluateOnNewDocument', { source: 'window.WebSocket = class { constructor() { throw new Error("Unexpected real WebSocket"); } };' });
    await cdp.call('Page.navigate', { url: serverOrigin + route });
    const evaluate = async (expression, awaitPromise = false) => {
      const r = await cdp.call('Runtime.evaluate', { expression, awaitPromise, returnByValue: true });
      if (r.exceptionDetails) throw Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
      return r.result.value;
    };
    let result;
    if (entry === null) {
      result = await waitUntil(async () => {
        const data = await evaluate('({result: document.body?.dataset.result, details: document.body?.dataset.details})');
        if (data?.result === 'FAIL') throw Error(data.details);
        if (data?.result && data.result !== 'PASS') throw Error(`${name}: unexpected status ${JSON.stringify(data.result)}`);
        return data?.result === 'PASS' ? { details: data.details } : null;
      }, 45000, name);
      result = result.details;
    } else {
      try { await waitUntil(() => evaluate(`typeof window.${entry} === 'function' && !!window.fixture || ${JSON.stringify(entry)} === 'runTunnelMonitorSafetyTests' && typeof window.${entry} === 'function'`), 20000, `${name} fixture`); } catch (e) { throw Error(`${e.message}; page=${JSON.stringify(await evaluate('({url:location.href,ready:document.readyState,body:document.body?.innerText?.slice(0,500),fixture:typeof window.fixture,runner:typeof window.runContextSafetyTests})'))}; blocked=${JSON.stringify(blocked)} errors=${JSON.stringify(errors)}`); }
      result = await deadline(evaluate(`window.${entry}()`, true), 180000, name);
    }
    validateResult(name, count, expected, result);
    if (blocked.length || errors.length) throw Error(`${name}: blocked network=${JSON.stringify(blocked)} errors=${JSON.stringify(errors)}`);
    console.log(`PASS ${name}: ${count} case(s)`);
    return count;
  } finally {
    ws?.close();
    if (child?.pid) {
      try { process.kill(-child.pid, 'SIGTERM'); } catch (e) { if (e.code !== 'ESRCH') throw e; }
      if (child.exitCode === null && child.signalCode === null) await Promise.race([new Promise(resolve => child.once('exit', resolve)), sleep(5000)]);
      try { process.kill(-child.pid, 'SIGKILL'); } catch (e) { if (e.code !== 'ESRCH') throw e; }
      if (child.exitCode === null && child.signalCode === null) await new Promise(resolve => child.once('exit', resolve));
    }
    activeChild = undefined;
    await rm(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  }
}
// Vite installs a process-wide SIGTERM handler that exits before our browser
// cleanup. Remove only listeners it adds; this runner owns its entire process.
const initialSigtermListeners = new Set(process.listeners('SIGTERM'));
let server;
try {
  if (process.argv.length !== 2) throw Error('This runner does not accept selectors or skip options');
  const expectedSuites = ['context', 'node hub', 'kernel context', 'inbound transition', 'inbound mutations', 'inbound reverse', 'relay context', 'relay route', 'tunnel monitor', 'kernel pending reload'];
  if (suites.length !== 10 || suites.some((suite, i) => suite[0] !== expectedSuites[i]) || suites.reduce((sum, suite) => sum + suite[3], 0) !== 72) {
    throw Error('Unexpected suite manifest or case total');
  }
  server = await createServer({ configFile: false, envFile: false, root, plugins: [react()], optimizeDeps: { entries: ['tests/context-safety.html', 'tests/kernel-pending.html', 'tests/tunnel-monitor-safety.html'] }, resolve: { alias: { '@': path.join(root, 'src') } }, server: { host: '127.0.0.1', port: 0, strictPort: true, hmr: false }, appType: 'mpa', logLevel: 'warn' });
  for (const listener of process.listeners('SIGTERM')) if (!initialSigtermListeners.has(listener)) process.removeListener('SIGTERM', listener);
  await new Promise((resolve, reject) => { server.httpServer.once('error', reject); server.httpServer.listen(0, '127.0.0.1', resolve); });
  const address = server.httpServer.address();
  if (address.address !== '127.0.0.1') throw Error('Vite is not bound to loopback');
  const origin = `http://127.0.0.1:${address.port}`;
  let total = 0;
  for (const suite of suites) { if (interrupted) throw Error(`Interrupted: ${interrupted}`); total += await runSuite(origin, suite); }
  if (interrupted) throw Error(`Interrupted: ${interrupted}`);
  console.log(`PASS all ${suites.length} suites: ${total} expected case reports matched; no skip/todo reports`);
} catch (e) { console.error(e?.stack || e); process.exitCode = 1; }
finally { await server?.close(); }
