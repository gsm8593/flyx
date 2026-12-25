// Rendered inbound -> node hub transition; all transport is fixture-intercepted.
window.runInboundTransitionTests = async () => {
  const f = window.fixture;
  const wait = (ms = 500) => new Promise((resolve) => setTimeout(resolve, ms));
  const check = (ok, message) => { if (!ok) throw Error(message); };
  const button = (text) => [...document.querySelectorAll('button')].find(b => b.textContent.trim() === text);
  const open = async () => {
    f.navigate('/inbound');
    await wait(800);
    check(button('新建入站') && !button('新建入站').disabled, 'create inbound unavailable');
    button('新建入站').click();
    await wait();
    check(button('去安装'), 'install handoff missing');
    return button('去安装');
  };
  const assertNoDialog = (description) => check(!document.body.textContent.includes('服务器会从官方'), description);
  f.noKernels(true);
  f.login(1);
  f.panel('a');
  await wait(800);
  (await open()).click();
  await wait(1000);
  check(document.body.textContent.includes('服务器会从官方'), 'current context handoff failed');
  const state = f.captured();
  check(state?.install?.nodeId === 1 && state.install.kernelType === 'xray' && state.install.contextMarker, 'route state missing origin');
  check(!JSON.stringify(state).includes(f.token(1)), 'route state contains credential');
  const install = [...document.querySelectorAll('[role=dialog] button')].find(b => b.textContent.trim() === '安装');
  check(install && !install.disabled, 'install confirmation missing');
  const before = f.requests.filter(x => x === '/kernel/install').length;
  install.click();
  await wait();
  check(f.requests.filter(x => x === '/kernel/install').length === before + 1, 'valid install did not dispatch');
  const results = ['valid actual inbound handoff and install'];
  for (const [name, sw] of [
    ['account', () => { f.login(2); f.login(1); }],
    ['panel', () => { f.panel('b'); f.panel('a'); }],
  ]) {
    (await open()).click();
    await wait(800);
    check(document.body.textContent.includes('服务器会从官方'), `${name} fresh handoff failed`);
    const origin = f.captured();
    const old = await open();
    sw();
    old.click();
    await wait(700);
    check(!document.body.textContent.includes('该服务器还没有安装'), `inbound form survived ${name} switch`);
    check(f.captured() === origin, `stale click navigated after ${name} switch`);
    f.navigate('/node', origin);
    await wait(800);
    assertNoDialog(`stale route accepted after ${name} A-B-A`);
    results.push(`inbound stale click and route rejected after ${name} A-B-A`);
  }
  f.navigate('/inbound'); await wait(500);
  f.navigate('/node', { install: { nodeId: 1, kernelType: 'xray' } });
  await wait(800);
  assertNoDialog('missing origin accepted');
  results.push('missing route origin rejected');
  return results;
};
