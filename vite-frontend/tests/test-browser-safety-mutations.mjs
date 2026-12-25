// Run real Chrome against an isolated copy, never mutate the working checkout.
import { spawnSync } from 'node:child_process';
import { cp, mkdtemp, readFile, rm, symlink, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const tmp = await mkdtemp(path.join(tmpdir(), 'flyx-browser-mutations-'));
const copy = path.join(tmp, 'frontend');
try {
  await cp(root, copy, { recursive: true, filter: source => !['node_modules', 'dist', '.vite'].includes(path.basename(source)) });
  await symlink(path.join(root, 'node_modules'), path.join(copy, 'node_modules'), 'dir');
  const variants = [
    { name: 'explicit skip', file: 'context-safety.browser.js', from: 'window.runContextSafetyTests = async () => {', to: "window.runContextSafetyTests = async () => { return Array.from({length: 7}, (_, i) => `SKIP case ${i}`);", error: 'context: skip/todo result rejected' },
    { name: 'explicit todo', file: 'context-safety.browser.js', from: 'window.runContextSafetyTests = async () => {', to: "window.runContextSafetyTests = async () => { return ['TODO case 1'];", error: 'context: skip/todo result rejected' },
    { name: 'missing case', file: 'context-safety.browser.js', from: '  return results;\n};\n\n// Run with ?hub', to: '  results.pop(); return results;\n};\n\n// Run with ?hub', error: 'context: expected 7 exact ordered case names' },
    { name: 'wrong name same count', file: 'context-safety.browser.js', from: '  return results;\n};\n\n// Run with ?hub', to: "  results[0] = 'unexpected case'; return results;\n};\n\n// Run with ?hub", error: 'context: expected 7 exact ordered case names' },
    { name: 'context assertion mutation', file: 'context-safety.browser.js', from: '    localStorage.getItem("token") === f.token(2),\n    "stale 401 cleared account B",', to: '    false,\n    "stale 401 cleared account B",', error: 'stale 401 cleared account B' },
    { name: 'transition assertion mutation', file: 'inbound-transition.browser.js', from: "  check(document.body.textContent.includes('服务器会从官方'), 'current context handoff failed');", to: "  check(false, 'current context handoff failed');", error: 'current context handoff failed' },
  ];
  for (const variant of variants) {
    const file = path.join(copy, 'tests', variant.file);
    const original = await readFile(file, 'utf8');
    if (original.split(variant.from).length !== 2) throw Error(`${variant.name}: mutation target not unique`);
    await writeFile(file, original.replace(variant.from, variant.to));
    try {
      const run = spawnSync(process.execPath, ['tests/run-browser-safety.mjs'], { cwd: copy, encoding: 'utf8', timeout: 240000, maxBuffer: 1024 * 1024 });
      const output = (run.stdout || '') + (run.stderr || '');
      if (run.error || run.signal || run.status !== 1 || !output.includes(variant.error) || output.includes('PASS all ')) {
        throw Error(`${variant.name}: wrong failure (status=${run.status}, signal=${run.signal}, error=${run.error})\n${output}`);
      }
      console.log(`PASS mutation ${variant.name}: runner exited 1 with expected diagnostic`);
    } finally {
      await writeFile(file, original);
    }
  }
} finally {
  await rm(tmp, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
}
