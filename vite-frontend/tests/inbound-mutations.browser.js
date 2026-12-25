// Rendered inbound events with mock transport; use a fresh ?transition page.
window.runInboundMutationTests = async () => {
  const f = window.fixture;
  const wait = (ms = 250) => new Promise(r => setTimeout(r, ms));
  const check = (v, m) => { if (!v) throw Error(m); };
  const button = text => [...document.querySelectorAll('button')].find(b => b.textContent.trim() === text);
  const must = (b, label) => { check(b && !b.disabled, `missing enabled ${label}`); return b; };
  const count = url => f.requests.filter(x => x === url).length;
  const open = async () => {
    f.navigate('/inbound'); await wait(700);
    check(document.body.textContent.includes('香港 Reality'), 'inbound list missing');
  };
  const sheet = async action => {
    const name = [...document.querySelectorAll('*')].find(e => e.textContent.trim() === '香港 Reality');
    must(name, 'inbound card').click(); await wait();
    must(button(action), action).click(); await wait();
  };
  const single = async (action, confirm) => { await sheet(action); return must(button(confirm), confirm); };
  const importForm = async () => {
    must(button('更多'), 'menu').dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0, pointerType: 'mouse' })); await wait();
    must([...document.querySelectorAll('[role=menuitem]')].find(e => e.textContent.trim() === '导入节点'), 'import action').click(); await wait();
    const input = document.querySelector('textarea');
    must(input, 'import text');
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set.call(input, 'vless://11111111-1111-4111-8111-111111111111@example.invalid:443#fixture');
    input.dispatchEvent(new Event('input', { bubbles: true })); await wait();
    return must(button('导入'), 'import submit');
  };
  const batch = async (action) => {
    must(button('更多'), 'menu').dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0, pointerType: 'mouse' })); await wait();
    must([...document.querySelectorAll('[role=menuitem]')].find(e => e.textContent.trim() === '批量操作'), 'batch mode').click(); await wait();
    must(button('全选'), 'select all').click(); await wait();
    if (action === '启用') return must(button(action), action);
    must(button(action), action).click(); await wait();
    if (action === '删除') {
      const dialog = document.querySelector('[role=dialog]');
      return must([...dialog.querySelectorAll('button')].find(b => b.textContent.trim() === '删除'), 'batch confirmation');
    }
    throw Error('unsupported batch');
  };
  const switches = [['account', () => { f.login(2); f.login(1); }], ['panel', () => { f.panel('b'); f.panel('a'); }]];
  f.inboundFixture(true); f.login(1); f.panel('a'); await open();
  const results = [];
  // Positive controls prove the handlers and modal validations are exercisable.
  let before = count('/inbound/toggle');
  must(document.querySelector('[role=switch]'), 'toggle').click(); await wait();
  check(count('/inbound/toggle') === before + 1, 'current toggle did not submit');
  let save = await single('出站', '保存并下发'); before = count('/inbound/split'); save.click(); await wait();
  check(count('/inbound/split') === before + 1, 'valid split did not submit');
  save = await importForm(); before = count('/inbound/import'); save.click(); await wait();
  check(count('/inbound/import') === before + 1, 'valid import did not submit');
  results.push('current toggle, split and import dispatch');
  for (const [name, sw] of switches) {
    const cases = [
      ['toggle', async () => must(document.querySelector('[role=switch]'), 'toggle'), '/inbound/toggle'],
      ['delete', () => single('删除', '确认删除'), '/inbound/delete'],
      ['reset', () => single('重置流量', '重置'), '/inbound/reset-traffic'],
      ['regenerate', () => single('换密钥', '重新生成'), '/inbound/regenerate'],
      ['split', () => single('出站', '保存并下发'), '/inbound/split'],
      ['tags', () => single('标签', '保存'), '/inbound/tags'],
      ['import', importForm, '/inbound/import'],
      ['batch toggle', () => batch('启用'), '/inbound/batch-toggle'],
      ['batch delete', () => batch('删除'), '/inbound/batch-delete'],
    ];
    for (const [kind, get, url] of cases) {
      await open(); const old = await get(); before = count(url);
      sw(); old.click(); await wait(500); old.click();
      check(count(url) === before, `${kind} dispatched after ${name} A-B-A`);
      results.push(`${kind}: ${name} A-B-A stale event blocked`);
    }
    await open();
    const pending = await single('删除', '确认删除');
    f.delayKernel('/inbound/delete'); before = count('/inbound/delete'); pending.click(); await wait();
    check(count('/inbound/delete') === before + 1, 'valid delete did not dispatch');
    sw(); await wait(700); const beforeReads = count('/inbound/list'); f.resolveKernel(); await wait(500);
    check(count('/inbound/list') === beforeReads, `late delete reloaded after ${name} switch`);
    results.push(`late delete completion ignored after ${name} A-B-A`);
    await open();
    const stale = await single('出站', '保存并下发');
    f.dropSplit(true); before = count('/inbound/split'); stale.click(); await wait(300);
    check(count('/inbound/split') === before + 1, 'recovery operation not dispatched');
    sw(); await wait(700); const reads = count('/inbound/list'); await wait(2200);
    check(count('/inbound/list') === reads, `recovery read after ${name} A-B-A`);
    f.dropSplit(false); results.push(`delayed recovery blocked after ${name} A-B-A`);
  }
  return results;
};
