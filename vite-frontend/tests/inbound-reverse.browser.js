// Rendered server -> inbound navigation with context-bound route state.
window.runInboundReverseTests = async () => {
  const f = window.fixture;
  const wait = (ms = 600) => new Promise(r => setTimeout(r, ms));
  const check = (v, m) => { if (!v) throw Error(m); };
  const nodePage = async () => {
    f.navigate('/node'); await wait(1000);
    const buttons = [...document.querySelectorAll('button')].filter(b => b.textContent.trim() === '1 入站');
    check(buttons.length > 0, 'node inbound link missing'); return buttons[0];
  };
  const names = () => document.body.textContent;
  f.inboundFixture(true); f.login(1); f.panel('a');
  (await nodePage()).click(); await wait(900);
  const origin = f.capturedInbound();
  check(origin?.nodeId === 1 && typeof origin.contextMarker === 'string', 'missing reverse route origin');
  check(!JSON.stringify(origin).includes(f.token(1)), 'route leaks credential');
  check(names().includes('香港 Reality') && !names().includes('东京 Reality'), 'fresh route did not filter');
  const results = ['fresh reverse route filters intended server'];
  for (const [name, sw] of [
    ['account', () => { f.login(2); f.login(1); }],
    ['panel', () => { f.panel('b'); f.panel('a'); }],
  ]) {
    const old = await nodePage();
    sw(); old.click(); await wait();
    check(!names().includes('客户端最终连上的节点'), `stale ${name} click navigated`);
    f.navigate('/inbound', origin); await wait(900);
    check(names().includes('香港 Reality') && names().includes('东京 Reality'), `stale ${name} route filtered`);
    results.push(`${name} A-B-A stale click and route rejected`);
  }
  f.navigate('/node'); await wait(); f.navigate('/inbound', { nodeId: 1 }); await wait(900);
  check(names().includes('香港 Reality') && names().includes('东京 Reality'), 'unmarked route filtered');
  results.push('unmarked route rejected');
  return results;
};
