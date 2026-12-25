import React, { useState } from "react";
import { createRoot } from "react-dom/client";
import axios from "axios";
import { KernelPanel } from "../src/pages/inbound/kernel-panel";
import { writeLoginSession } from "../src/utils/session";

const token = (id: number) =>
  `fixture.${btoa(JSON.stringify({ sub: String(id), exp: 4102444800 }))}.fixture`;
const login = (id: number) =>
  writeLoginSession({ token: token(id), role_id: 0, name: `account-${id}` });
const calls: string[] = [];
let settle: (() => void) | undefined;
let responseCode = 0;
axios.defaults.baseURL = "http://fixture-a/api/v1/";
axios.defaults.adapter = (config) => {
  calls.push(String(config.url));
  return new Promise((resolve) => {
    settle = () =>
      resolve({
        data: { code: responseCode, msg: "fixture", data: null },
        status: 200,
        statusText: "OK",
        headers: {},
        config,
      });
  });
};
login(1);
const kernel = {
  id: 19,
  nodeId: 1,
  nodeName: "Fixture node",
  kernelType: "xray",
  enabled: true,
  nodeOnline: true,
  status: "running",
  synced: true,
  inboundCount: 0,
  version: "1.0",
} as any;
let toggle: () => void = () => {};
let rerender: () => void = () => {};
function Fixture() {
  const [shown, setShown] = useState(true);
  const [, update] = useState(0);
  toggle = () => setShown((v) => !v);
  rerender = () => update((v) => v + 1);
  return shown ? (
    <KernelPanel
      caps={
        {
          kernels: [
            {
              type: "xray",
              name: "Fixture Xray",
              implemented: true,
              versions: ["1.0"],
            },
          ],
        } as any
      }
      kernels={[kernel]}
      nodes={[{ id: 1, name: "Fixture node", status: 1 } as any]}
      contextCurrent={() => true}
      installRequest={null}
      onInstallRequestHandled={() => {}}
      onChanged={() => {}}
    />
  ) : (
    <p>navigated</p>
  );
}
createRoot(document.getElementById("root")!).render(<Fixture />);
const wait = () => new Promise((resolve) => setTimeout(resolve, 100));
const check = (value: unknown, message: string) => {
  if (!value) throw Error(message);
};
const restart = () =>
  document.querySelector('button[aria-label="重启"]') as HTMLButtonElement;
const clear = () =>
  [...document.querySelectorAll("button")].find((b) =>
    b.textContent?.includes("独立核实后清除"),
  ) as HTMLButtonElement;
const dialogButton = (label: string) =>
  [...document.querySelectorAll('[role="dialog"] button')].find(
    (button) => button.textContent?.trim() === label,
  ) as HTMLButtonElement;
const accessibleClick = (button: HTMLButtonElement, name: string) => {
  check(button && !button.disabled, `${name} unavailable`);
  button.scrollIntoView({ block: "center" });
  const rect = button.getBoundingClientRect();
  const hit = document.elementFromPoint(
    rect.left + rect.width / 2,
    rect.top + rect.height / 2,
  );
  check(hit && button.contains(hit), `${name} is obscured or inaccessible`);
  button.click();
};
const closeDialog = async () => {
  accessibleClick(dialogButton("取消"), "dialog close");
  await wait();
  check(!document.querySelector('[role="dialog"]'), "dialog did not close");
};
const clearAccessible = () => {
  check(!document.querySelector('[role="dialog"]'), "clear behind dialog");
  accessibleClick(clear(), "verification clear");
};
async function run() {
  await wait();
  if (location.hash === "#reload") {
    check(
      restart().disabled && clear() && !clear().disabled,
      "reload lost unresolved operation",
    );
    window.confirm = () => true;
    clearAccessible();
    await wait();
    check(!restart().disabled, "post-reload verified clear failed");
    return "rendered duplicate, navigation/remount, account/panel A-B-A, timeout-like outcome, verification, acceptance and reload: PASS";
  }
  check(restart() && !restart().disabled, "restart initially enabled");
  restart().click();
  restart().click();
  await wait();
  check(calls.length === 1, "duplicate in-flight request dispatched");
  check(restart().disabled && clear().disabled, "in-flight record not locked");
  toggle();
  await wait();
  toggle();
  await wait();
  check(restart().disabled, "remount lost lock");
  login(2);
  rerender();
  await wait();
  check(!restart().disabled, "account scope leaked");
  login(1);
  rerender();
  await wait();
  check(restart().disabled && clear().disabled, "A-B-A lost active lock");
  axios.defaults.baseURL = "http://fixture-b/api/v1/";
  rerender();
  await wait();
  check(!restart().disabled, "panel scope leaked");
  axios.defaults.baseURL = "http://fixture-a/api/v1/";
  rerender();
  await wait();
  check(restart().disabled && clear().disabled, "panel A-B-A lost active lock");
  responseCode = -1;
  settle!();
  await wait();
  check(
    restart().disabled && !clear().disabled,
    "unknown outcome did not remain locked",
  );
  check(
    document.body.textContent?.includes("其他账户、会话、标签页、设备或后端"),
    "scope warning omits other accounts or sessions",
  );
  window.confirm = () => false;
  clearAccessible();
  await wait();
  check(restart().disabled, "cancel cleared lock");
  window.confirm = () => true;
  clearAccessible();
  await wait();
  check(!restart().disabled, "verified clear failed");
  restart().click();
  await wait();
  check(calls.length === 2, "post-clear operation not dispatched");
  responseCode = 0;
  settle!();
  await wait();
  check(
    restart().disabled && !clear().disabled,
    "accepted response incorrectly cleared lock",
  );
  clearAccessible();
  await wait();
  const exact = (label: string) =>
    [...document.querySelectorAll("button")].find(
      (button) => button.textContent?.trim() === label,
    ) as HTMLButtonElement;
  (
    document.querySelector('button[aria-label="更多操作"]') as HTMLButtonElement
  ).click();
  await wait();
  check(exact("换版本"), "change version action missing");
  exact("换版本").click();
  await wait();
  const install = [...document.querySelectorAll('[role="dialog"] button')].find(
    (button) => button.textContent?.trim() === "安装",
  ) as HTMLButtonElement;
  check(install && !install.disabled, "valid install unavailable");
  install.click();
  install.click();
  await wait();
  check(
    calls.filter((url) => url === "/kernel/install").length === 1,
    "install duplicate dispatched",
  );
  check(clear().disabled, "install cleared while in flight");
  responseCode = -1;
  settle!();
  await wait();
  check(clear() && !clear().disabled, "install unknown not retained");
  check(
    document
      .querySelector('[role="dialog"]')
      ?.textContent?.includes("关闭此对话框"),
    "install recovery instructions missing",
  );
  check(install.disabled, "install retry enabled while unresolved");
  await closeDialog();
  clearAccessible();
  await wait();
  (
    document.querySelector('button[aria-label="更多操作"]') as HTMLButtonElement
  ).click();
  await wait();
  check(exact("卸载"), "remove action missing");
  exact("卸载").click();
  await wait();
  const remove = [...document.querySelectorAll('[role="dialog"] button')].find(
    (button) => button.textContent?.trim() === "卸载",
  ) as HTMLButtonElement;
  check(remove && !remove.disabled, "remove confirmation unavailable");
  const before = calls.length;
  remove.click();
  remove.click();
  await wait();
  check(calls.length === before + 1, "remove duplicate dispatched");
  responseCode = -1;
  settle!();
  await wait();
  check(
    clear() && !clear().disabled && restart().disabled,
    "remove unknown not retained",
  );
  check(
    document
      .querySelector('[role="dialog"]')
      ?.textContent?.includes("关闭此对话框"),
    "remove recovery instructions missing",
  );
  check(
    remove.disabled && dialogButton("强制删除").disabled,
    "removal retries enabled while unresolved",
  );
  await closeDialog();
  clearAccessible();
  await wait();
  check(!restart().disabled, "removal verified clear failed");
  restart().click();
  await wait();
  responseCode = 0;
  settle!();
  await wait();
  check(
    restart().disabled && !clear().disabled,
    "reload setup did not retain record",
  );
  location.hash = "reload";
  location.reload();
  return "reloading";
}
run()
  .then((message) => {
    if (message !== "reloading") {
      document.body.dataset.result = "PASS";
      document.body.dataset.details = message;
    }
  })
  .catch((error) => {
    document.body.dataset.result = "FAIL";
    document.body.dataset.details = String(error?.stack || error);
  });
