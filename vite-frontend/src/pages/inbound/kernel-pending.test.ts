import { test } from "node:test";
import assert from "node:assert/strict";

import { createKernelPendingStore } from "./kernel-pending.ts";

function storage() {
  const values = new Map<string, string>();

  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => {
      values.set(key, value);
    },
  };
}

test("locks conflicting kernel operations until explicitly verified; scope and targets separate", () => {
  const s = storage();
  const a = createKernelPendingStore(() => s, "panel-a-account-1");
  const id = a.start(1, "xray", "install")!;

  assert.ok(id);
  assert.equal(a.start(1, "xray", "restart"), null);
  assert.ok(a.start(2, "xray", "restart"));
  assert.ok(a.start(1, "singbox", "restart"));
  const b = createKernelPendingStore(() => s, "panel-b-account-1");

  assert.ok(b.start(1, "xray", "restart"));
  assert.equal(a.clearVerified(id), false);
  a.finish(id);
  assert.equal(a.start(1, "xray", "remove"), null);
  const reload = createKernelPendingStore(() => s, "panel-a-account-1");

  assert.equal(reload.start(1, "xray", "remove"), null);
  assert.equal(reload.clearVerified(id), true);
  assert.ok(reload.start(1, "xray", "remove"));
});

test("storage failures, corruption, or external changes fail closed", () => {
  const s = storage();
  const failed = createKernelPendingStore(
    () => ({
      getItem: s.getItem,
      setItem: () => {
        throw Error("quota");
      },
    }),
    "blocked",
  );

  assert.equal(failed.start(1, "xray", "restart"), null);
  assert.equal(failed.getSnapshot().available, false);
  s.setItem("bad", "invalid");
  const corrupt = createKernelPendingStore(() => s, "bad");

  assert.equal(corrupt.start(1, "xray", "start"), null);
  const changed = createKernelPendingStore(() => s, "changed");

  s.setItem("changed", "[]");
  assert.equal(changed.start(1, "xray", "start"), null);
  assert.equal(changed.getSnapshot().available, false);
});
