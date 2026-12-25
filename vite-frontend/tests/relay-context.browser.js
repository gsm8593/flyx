// Node -> relay carries a non-secret origin marker, and rejects stale intents.
window.runRelayRouteTests = async () => {
  const f = window.fixture, wait = (ms = 1100) => new Promise(r => setTimeout(r, ms));
  const check = (v, m) => { if (!v) throw Error(m); };
  const node = async () => { f.navigate('/node'); await wait(); const b = [...document.querySelectorAll('button')].find(e => e.textContent.trim() === '1 隧道'); check(b, 'node tunnel link missing'); return b; };
  const query = () => document.querySelector('input[placeholder*="搜索隧道"]')?.value;
  f.inboundFixture(true); f.relayFixture(true); f.login(1); f.panel('a');
  (await node()).click(); await wait(); const origin = f.capturedRelay();
  check(origin?.tab === 'tunnels' && origin.query && origin.contextMarker && query() === origin.query, 'fresh relay handoff failed');
  const results = ['fresh node-to-relay handoff'];
  for (const [name, sw] of [['account', () => { f.login(2); f.login(1); }], ['panel', () => { f.panel('b'); f.panel('a'); }]]) {
    const old = await node(); sw(); old.click(); await wait();
    check(document.body.textContent.includes('服务器'), `stale ${name} node click navigated`);
    f.navigate('/relay', origin); await wait();
    check(query() !== origin.query, `stale ${name} route filtered relay`);
    results.push(`${name} A-B-A stale click and route rejected`);
  }
  return results;
};

// Run in a fresh ?transition fixture, against intercepted transport only.
window.runRelayContextTests = async () => {
  const f = window.fixture, wait = (ms = 300) => new Promise(r => setTimeout(r, ms));
  const check = (v, m) => { if (!v) throw Error(m); };
  const count = u => f.requests.filter(x => x === u).length;
  const btn = (text, root = document) => [...root.querySelectorAll('button')].find(b => b.textContent.trim() === text);
  const must = (x, label) => { check(x && !x.disabled, `missing ${label}`); return x; };
  const until = async (get, label, timeout = 5000) => {
    const deadline = Date.now() + timeout;
    do {
      const value = get();
      if (value) return value;
      await wait(50);
    } while (Date.now() < deadline);
    throw Error(`timed out waiting for ${label}`);
  };
  const dialog = title => [...document.querySelectorAll('[role=dialog][data-state=open]')]
    .find(d => d.querySelector('h2')?.textContent.trim() === title);
  const go = async tab => {
    f.navigate('/inbound'); await wait(450); f.navigate('/relay'); await wait(1300);
    must(btn(tab), tab).click(); await wait(1200);
    check(Boolean(btn(tab === '规则' ? '新建规则' : '新建隧道')), `failed to open ${tab}`);
  };
  const form = async () => {
    await go('规则'); must(btn('新建规则'), 'new rule').click(); await wait();
    const d = must(document.querySelector('[role=dialog]'), 'form');
    const input = d.querySelector('input'), select = d.querySelector('select'), textarea = d.querySelector('textarea');
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, 'Fixture rule'); input.dispatchEvent(new Event('input', { bubbles: true }));
    select.value = '1'; select.dispatchEvent(new Event('change', { bubbles: true }));
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set.call(textarea, 'example.com:443'); textarea.dispatchEvent(new Event('input', { bubbles: true }));
    await wait(); return must(btn('创建规则', d), 'submit');
  };
  const ruleDelete = async () => {
    await go('规则'); const row = [...document.querySelectorAll('[role=button]')].find(e => e.innerText?.includes('上海移动 → 香港'));
    must(row, 'rule row').click(); await wait(); must(btn('删除'), 'rule delete').click(); await wait();
    return must(btn('删除', document.querySelector('[role=dialog]')), 'confirm rule delete');
  };
  const tunnelDelete = async () => {
    await go('隧道');
    const row = [...document.querySelectorAll('[role=button].phone-card')].find(e => e.textContent.includes('上海移动 端口转发'));
    must(row, 'tunnel card').click();
    const sheet = await until(() => dialog('上海移动 端口转发'), 'tunnel action sheet');
    must(btn('删除', sheet), 'tunnel delete').click();
    const d = await until(() => dialog('删除隧道'), 'tunnel delete dialog');
    check(d.textContent.includes('上海移动 端口转发'), 'wrong tunnel delete dialog');
    const confirm = await until(() => {
      const button = btn('迁移规则后删除该隧道', d);
      return button && !button.disabled && button;
    }, 'enabled tunnel delete after preview');
    check(d.textContent.includes('发现关联规则') && d.textContent.includes('上海移动 → 香港'), 'tunnel dependency preview was not rendered');
    return confirm;
  };
  f.relayFixture(true); f.login(1); f.panel('a'); const results = [];
  let before = count('/forward/create'); (await form()).click(); await wait(500);
  check(count('/forward/create') === before + 1, 'valid rule create did not dispatch'); results.push('valid rule create');
  before = count('/forward/delete'); (await ruleDelete()).click(); await wait(500);
  check(count('/forward/delete') === before + 1, 'current rule delete did not dispatch'); results.push('current rule delete');
  before = count('/tunnel/delete-with-forwards'); (await tunnelDelete()).click(); await wait(500);
  check(count('/tunnel/delete-with-forwards') === before + 1, 'tunnel delete did not dispatch'); results.push('current tunnel delete');
  for (const [name, sw] of [['account', () => { f.login(2); f.login(1); }], ['panel', () => { f.panel('b'); f.panel('a'); }]]) {
    for (const [kind, prepare, url] of [['rule create', form, '/forward/create'], ['rule delete', ruleDelete, '/forward/delete'], ['tunnel delete', tunnelDelete, '/tunnel/delete-with-forwards']]) {
      const old = await prepare(); before = count(url); sw(); old.click(); await wait(600); old.click();
      check(count(url) === before, `${kind} dispatched after ${name} A-B-A`); results.push(`${kind}: ${name} A-B-A`);
    }
    let old = await ruleDelete(); f.failForwardDelete(true); f.delayKernel('/forward/delete'); before = count('/forward/delete'); old.click(); await wait();
    check(count('/forward/delete') === before + 1, 'delete was not dispatched'); sw(); await wait(700);
    const force = count('/forward/force-delete'); let confirmed = 0; const original = window.confirm; window.confirm = () => { confirmed++; return true; };
    f.resolveKernel(); await wait(500); window.confirm = original; f.failForwardDelete(false);
    check(!confirmed && count('/forward/force-delete') === force, `late delete prompted or forced after ${name} switch`); results.push(`late delete: ${name}`);
    old = await form(); f.dropForward(true); before = count('/forward/create'); old.click(); await wait(300);
    check(count('/forward/create') === before + 1, 'drop create not dispatched'); sw(); await wait(800);
    const reads = count('/forward/list'); await wait(2200); f.dropForward(false);
    check(count('/forward/list') === reads, `recovery polled after ${name} switch`); results.push(`recovery: ${name}`);
    old = await tunnelDelete(); f.delayKernel('/tunnel/delete-with-forwards'); before = count('/tunnel/delete-with-forwards'); old.click(); await wait();
    check(count('/tunnel/delete-with-forwards') === before + 1, 'tunnel delete not dispatched'); sw(); await wait(800);
    const tunnelReads = count('/tunnel/list'); f.resolveKernel(); await wait(500);
    check(count('/tunnel/list') === tunnelReads, `late tunnel completion refreshed after ${name} switch`); results.push(`late tunnel: ${name}`);
  }
  return results;
};
