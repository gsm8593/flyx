import React from "react";
import { createRoot } from "react-dom/client";
import axios from "axios";
import { Toaster, toast } from "react-hot-toast";
import { TunnelMonitorView } from "../src/pages/node/tunnel-monitor-view";
import { writeLoginSession } from "../src/utils/session";

// Run only on a disposable local origin: all network requests are intercepted.
const root = createRoot(document.getElementById("root")!);
const token = (id: number) =>
  `fixture.${btoa(JSON.stringify({ sub: String(id) }))}.fixture`;
const login = (id: number) =>
  writeLoginSession({ token: token(id), role_id: 0, name: `account-${id}` });
let held: (() => void) | undefined;
let hold = false;
let fail = false;
let requests = 0;
let holdDetail = false;
let detailHeld: (() => void) | undefined;
let detailRequests = 0;
axios.defaults.adapter = (config) => {
  const url = String(config.url);
  const result = (data: unknown) => ({
    data,
    status: 200,
    statusText: "OK",
    headers: {},
    config,
  });
  if (url === "/monitor/tunnels/7/quality") {
    detailRequests++;
    if (holdDetail) {
      holdDetail = false;
      return new Promise((resolve) => {
        detailHeld = () =>
          resolve(result({ code: 1, msg: "STALE-DETAIL", data: null }));
      });
    }
  }
  if (url === "/monitor/tunnels") {
    requests++;
    if (hold) {
      hold = false;
      return new Promise((resolve) => {
        held = () =>
          resolve(result({ code: 1, msg: "STALE-ERROR", data: null }));
      });
    }
    if (fail)
      return Promise.resolve(
        result({ code: 1, msg: "CURRENT-ERROR", data: null }),
      );
    return Promise.resolve(
      result({
        code: 0,
        msg: "",
        data: [{ id: 7, name: "Fixture tunnel", status: 1 }],
      }),
    );
  }
  return Promise.resolve(result({ code: 0, msg: "", data: [] }));
};
const sleep = (ms = 100) => new Promise((resolve) => setTimeout(resolve, ms));
const assert = (condition: unknown, message: string) => {
  if (!condition) throw Error(message);
};
async function waitFor(predicate: () => unknown, message: string) {
  for (let n = 0; n < 100; n++) {
    if (predicate()) return;
    await sleep(20);
  }
  throw Error(message);
}
async function run() {
  login(1);
  hold = true;
  root.render(
    <>
      <Toaster />
      <TunnelMonitorView />
    </>,
  );
  await waitFor(() => held, "initial tunnel request not held");
  login(2);
  login(1);
  await waitFor(() => requests >= 2, "new scope did not load");
  held!();
  await sleep(250);
  assert(
    !document.body.textContent?.includes("STALE-ERROR"),
    "stale error was displayed",
  );
  fail = true;
  const refresh = [...document.querySelectorAll("button")].find((button) =>
    button.textContent?.includes("刷新"),
  );
  assert(refresh, "refresh button missing");
  refresh!.click();
  await waitFor(
    () => document.body.textContent?.includes("CURRENT-ERROR"),
    "current error was not displayed",
  );
  assert(
    document
      .querySelector('[role="status"]')
      ?.textContent?.includes("CURRENT-ERROR"),
    "current error toast was not displayed",
  );
  toast.dismiss();
  fail = false;
  holdDetail = true;
  const row = [...document.querySelectorAll('[role="button"]')].find(
    (element) => element.textContent?.includes("Fixture tunnel"),
  ) as HTMLElement | undefined;
  assert(row, "fixture tunnel row missing");
  row!.click();
  await waitFor(() => detailHeld, "detail request not held");
  login(2);
  login(1);
  await waitFor(
    () => document.body.textContent?.includes("Fixture tunnel"),
    "tunnel list not restored",
  );
  detailHeld!();
  await sleep(250);
  assert(
    !document.body.textContent?.includes("STALE-DETAIL"),
    "stale detail error was displayed",
  );
  assert(
    detailRequests >= 2,
    "detail and initial history requests not dispatched",
  );
  const original = crypto.getRandomValues;
  Object.defineProperty(crypto, "getRandomValues", {
    configurable: true,
    value: () => {
      throw Error("fixture entropy failure");
    },
  });
  try {
    login(2);
    await waitFor(
      () =>
        document
          .querySelector('[role="alert"]')
          ?.textContent?.includes("安全随机数"),
      "randomness failure alert missing",
    );
    assert(
      !document.body.textContent?.includes("刷新"),
      "monitor remained mounted without randomness",
    );
    const before = requests;
    await sleep(150);
    assert(requests === before, "monitor dispatched without randomness");
  } finally {
    Object.defineProperty(crypto, "getRandomValues", {
      configurable: true,
      value: original,
    });
  }
  login(1);
  await waitFor(
    () => requests >= 3 && document.body.textContent?.includes("刷新"),
    "monitor did not recover after context refresh",
  );
  return "PASS: stale list/detail A-B-A errors suppressed, current error toast shown, entropy failure closed and recovered";
}
Object.assign(window, { runTunnelMonitorSafetyTests: run });
