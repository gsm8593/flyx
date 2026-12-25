// Run in the fixture's browser console, or evaluate window.runContextSafetyTests().
// The fixture intercepts every axios request; no backend writes occur.
window.runContextSafetyTests = async () => {
  const f = window.fixture;
  const wait = (ms = 100) => new Promise((resolve) => setTimeout(resolve, ms));
  const check = (condition, message) => {
    if (!condition) throw new Error(message);
  };
  const click = (text) => {
    const button = [...document.querySelectorAll("button")].find((b) =>
      b.textContent.includes(text),
    );
    check(button, `Missing button: ${text}`);
    button.click();
    return button;
  };
  const fill = (placeholder, value) => {
    const input = document.querySelector(`input[placeholder="${placeholder}"]`);
    check(input, `Missing input: ${placeholder}`);
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    ).set.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  };
  const results = [];
  f.login(1);
  await wait();
  let pending = f.request401();
  f.login(2);
  f.resolve();
  await pending;
  check(
    localStorage.getItem("token") === f.token(2),
    "stale 401 cleared account B",
  );
  results.push("stale 401 after account switch");
  pending = f.request401();
  f.login(1);
  f.login(2);
  f.resolve();
  await pending;
  check(
    localStorage.getItem("token") === f.token(2),
    "A-B-A 401 cleared current session",
  );
  results.push("stale 401 after A-B-A");
  f.panel("a");
  f.reject401(true);
  pending = f.request401();
  f.panel("b");
  f.panel("a");
  f.resolve();
  await pending;
  check(
    localStorage.getItem("token") === f.token(2),
    "HTTP 401 from old panel cleared session",
  );
  results.push("stale HTTP 401 after panel A-B-A");
  f.reject401(false);
  await wait();
  f.delayServices(true);
  click("Open monitor");
  await wait(300);
  click("添加监控");
  await wait();
  check(
    document.body.textContent.includes("检查间隔(秒)"),
    "monitor editor did not open",
  );
  fill("例如: Google DNS", "fixture monitor");
  fill("例如: 8.8.8.8:53", "127.0.0.1:80");
  await wait();
  const oldCreate = [...document.querySelectorAll("button")].find(
    (b) => b.textContent.trim() === "创建",
  );
  check(oldCreate && !oldCreate.disabled, "enabled create button missing");
  f.login(1);
  f.login(2);
  oldCreate.click(); // Before React processes the context switch.
  await wait();
  check(
    !document.body.textContent.includes("检查间隔(秒)"),
    "stale editor remained open",
  );
  check(
    !document.body.textContent.includes("返回服务器"),
    "stale monitor detail remained open",
  );
  oldCreate.click();
  f.resolve();
  await wait();
  check(
    !document.body.textContent.includes("STALE-MONITOR"),
    "late monitor list crossed contexts",
  );
  check(
    !f.requests.some((url) =>
      /\/monitor\/services\/(create|update|delete|run)/.test(url),
    ),
    "stale monitor mutation sent",
  );
  results.push("monitor editor, detail and delayed data invalidated on A-B-A");
  f.delayServices(false);
  click("Open monitor");
  await wait(300);
  click("添加监控");
  await wait();
  f.login(2);
  await wait();
  check(
    !document.body.textContent.includes("检查间隔(秒)"),
    "same-account new session retained editor",
  );
  check(
    !document.body.textContent.includes("返回服务器"),
    "same-account new session retained detail",
  );
  results.push("same-account session reset invalidates monitor");
  click("Open monitor");
  await wait(300);
  click("添加监控");
  await wait();
  f.panel("b");
  f.panel("a");
  await wait();
  check(
    !document.body.textContent.includes("返回服务器"),
    "panel switch retained monitor detail",
  );
  check(
    !document.body.textContent.includes("检查间隔(秒)"),
    "panel switch retained monitor editor",
  );
  results.push("panel A-B-A invalidates monitor detail and editor");
  click("Open monitor");
  await wait(300);
  click("添加监控");
  await wait();
  fill("例如: Google DNS", "fixture monitor");
  fill("例如: 8.8.8.8:53", "127.0.0.1:80");
  await wait();
  const positiveCreate = [...document.querySelectorAll("button")].find(
    (b) => b.textContent.trim() === "创建",
  );
  check(
    positiveCreate && !positiveCreate.disabled,
    "enabled create button missing",
  );
  positiveCreate.click();
  await wait();
  check(
    f.requests.includes("/monitor/services/create"),
    "valid monitor did not submit in current context",
  );
  results.push("valid monitor form submits in current context");
  return results;
};

// Run with ?hub to exercise the real NodeHubPage and server action sheet.
window.runNodeHubSafetyTest = async () => {
  const wait = (ms = 200) => new Promise((resolve) => setTimeout(resolve, ms));
  const check = (ok, message) => {
    if (!ok) throw new Error(message);
  };
  const button = (text) =>
    [...document.querySelectorAll("button")].find(
      (b) => b.textContent.trim() === text,
    );
  window.fixture.login(1);
  await wait(1200);
  mustNodeTab();
  await wait(700);
  const node = [...document.querySelectorAll("span")].find(
    (e) => e.textContent.trim() === "香港 HKT",
  );
  check(node, "fixture node not rendered");
  node.click();
  await wait();
  check(button("监控"), "monitor action missing");
  button("监控").click();
  await wait(1000);
  check(button("添加监控"), "monitor detail missing");
  button("添加监控").click();
  await wait();
  check(
    document.body.textContent.includes("检查间隔(秒)"),
    "monitor editor missing",
  );
  const oldCreate = button("创建");
  check(oldCreate && !oldCreate.disabled, "enabled create button missing");
  for (const [placeholder, value] of [
    ["例如: Google DNS", "fixture monitor"],
    ["例如: 8.8.8.8:53", "127.0.0.1:80"],
  ]) {
    const input = document.querySelector(`input[placeholder="${placeholder}"]`);
    check(input, `Missing input: ${placeholder}`);
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    ).set.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  }
  await wait();
  window.fixture.login(2);
  window.fixture.login(1);
  oldCreate.click();
  await wait(500);
  check(
    !document.body.textContent.includes("返回服务器"),
    "hub monitor detail survived switch",
  );
  check(
    !document.body.textContent.includes("检查间隔(秒)"),
    "hub monitor editor survived switch",
  );
  check(
    !window.fixture.requests.some((url) =>
      /\/monitor\/services\/(create|update|delete|run)/.test(url),
    ),
    "stale mutation dispatched",
  );
  return "real node hub monitor and editor invalidated across A-B-A";

  function mustNodeTab() {
    const tab = button("服务器");
    check(tab, "node tab missing");
    tab.click();
  }
};

// Exercise real kernel dialogs, including actions fired before React remounts.
window.runKernelSafetyTests = async () => {
  const f = window.fixture;
  const wait = (ms = 300) => new Promise((r) => setTimeout(r, ms));
  const check = (v, m) => {
    if (!v) throw Error(m);
  };
  const button = (label) =>
    [...document.querySelectorAll("button")].find(
      (b) => b.textContent.trim() === label,
    );
  const must = (b, name) => {
    check(b && !b.disabled, `Missing enabled ${name}`);
    return b;
  };
  const count = (url) => f.requests.filter((x) => x === url).length;
  const panel = async () => {
    must(button("内核"), "kernel tab").click();
    await wait(700);
    check(
      document.querySelector('button[aria-label="更多操作"]'),
      "kernel row missing",
    );
  };
  const sheet = async () => {
    must(
      document.querySelector('button[aria-label="更多操作"]'),
      "kernel sheet",
    ).click();
    await wait();
  };
  const install = async () => {
    await sheet();
    must(button("换版本"), "change version").click();
    await wait();
    const dialog = document.querySelector('[role="dialog"]');
    check(
      dialog && dialog.textContent.includes("服务器会从官方"),
      "install dialog missing",
    );
    return must(
      [...dialog.querySelectorAll("button")].find(
        (b) => b.textContent.trim() === "安装",
      ),
      "install",
    );
  };
  const removal = async () => {
    await sheet();
    must(button("卸载"), "remove action").click();
    await wait();
    const dialog = document.querySelector('[role="dialog"]');
    check(
      dialog && dialog.textContent.includes("确定从"),
      "remove dialog missing",
    );
    return must(
      [...dialog.querySelectorAll("button")].find(
        (b) => b.textContent.trim() === "卸载",
      ),
      "remove confirmation",
    );
  };
  const switchAccount = () => {
    f.login(2);
    f.login(1);
  };
  const switchPanel = () => {
    f.panel("b");
    f.panel("a");
  };
  f.login(1);
  f.panel("a");
  await wait(700);
  const results = [];
  must(button("服务器"), "node tab").click();
  await wait();
  f.delayKernel("/kernel/list");
  must(button("内核"), "kernel tab").click();
  await wait();
  switchPanel();
  await wait(700);
  f.resolveKernel();
  await wait(500);
  await panel();
  check(
    document.body.textContent.includes("Fixture Xray"),
    "stale list replaced current kernel list",
  );
  results.push("delayed kernel list ignored after panel switch");
  for (const [name, sw] of [
    ["account", switchAccount],
    ["panel", switchPanel],
  ]) {
    for (const [kind, open, url] of [
      ["install", install, "/kernel/install"],
      ["remove", removal, "/kernel/control"],
      [
        "control",
        async () => {
          await sheet();
          return must(button("停止"), "stop control");
        },
        "/kernel/control",
      ],
    ]) {
      await panel();
      const old = await open();
      const before = count(url);
      sw();
      old.click();
      await wait(600);
      old.click();
      check(count(url) === before, `${kind} dispatched after ${name} switch`);
      check(
        !document.querySelector('[role="dialog"]'),
        `${kind} dialog survived ${name} switch`,
      );
      results.push(`${kind} invalidated by ${name} A-B-A`);
    }
  }
  for (const [kind, open, url] of [
    ["install", install, "/kernel/install"],
    ["remove", removal, "/kernel/control"],
    [
      "control",
      async () => {
        await sheet();
        return must(button("停止"), "stop control");
      },
      "/kernel/control",
    ],
  ]) {
    await panel();
    const action = await open();
    f.delayKernel(url);
    const before = count(url);
    action.click();
    await wait();
    check(count(url) === before + 1, `${kind} not dispatched`);
    const activeClear = button("独立核实后清除");
    check(activeClear && activeClear.disabled, `${kind} in-flight record can be cleared`);
    const restart = document.querySelector('button[aria-label="重启"]');
    check(restart && restart.disabled, `${kind} did not lock conflicting restart`);
    const controlsBefore = count("/kernel/control");
    restart.click();
    await wait();
    check(count("/kernel/control") === controlsBefore, `${kind} allowed conflicting restart`);
    switchAccount();
    await wait(700);
    const loads = count("/kernel/list");
    f.resolveKernel();
    await wait(500);
    check(
      count("/kernel/list") === loads,
      `${kind} late response reloaded new context`,
    );
    check(
      !document.querySelector('[role="dialog"]'),
      `${kind} late response restored dialog`,
    );
    results.push(`${kind} delayed response ignored`);
    await panel();
    const unresolvedRestart = document.querySelector('button[aria-label="重启"]');
    check(unresolvedRestart && unresolvedRestart.disabled, `${kind} unresolved record did not retain lock`);
    const unresolvedControls = count("/kernel/control");
    unresolvedRestart.click();
    await wait();
    check(count("/kernel/control") === unresolvedControls, `${kind} unresolved record allowed restart`);
    const clear = must(button("独立核实后清除"), "independent verification clear");
    const confirm = window.confirm;
    let prompt = "";
    try {
      // The transport is simulated; acknowledge the rendered verification prompt only
      // after its delayed request has settled, never by changing storage directly.
      window.confirm = (message) => { prompt = message; return true; };
      clear.click();
      await wait();
    } finally {
      window.confirm = confirm;
    }
    check(prompt.includes("独立核实"), `${kind} verification confirmation missing`);
    check(!button("独立核实后清除"), `${kind} pending record not cleared`);
    must(document.querySelector('button[aria-label="重启"]'), "restart after verification");
    results.push(`${kind} blocks conflicts until independent verification is confirmed`);
  }
  return results;
};
