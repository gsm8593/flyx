import { strict as assert } from "node:assert";
import { test } from "node:test";

import { createOperationStore, operationTimeout } from "./operation-store.ts";

function memoryStorage() {
  const data = new Map<string, string>();

  return {
    getItem: (key: string) => data.get(key) ?? null,
    setItem: (key: string, value: string) => {
      data.set(key, value);
    },
    data,
  };
}
const nodes = [
  { id: 1, name: "one" },
  { id: 2, name: "two" },
];

test("before dispatch records unknown outcomes and blocks repeat requests across remount and reload", () => {
  const storage = memoryStorage();
  const store = createOperationStore(() => storage);
  const id = store.start("upgrade", nodes, "v1", "stable");

  assert.ok(id);
  assert.equal(store.getSnapshot().active.has(id), true);
  assert.equal(store.clearNode(id, 1), false);
  assert.equal(store.start("rollback", [nodes[0]]), null);
  const reloaded = createOperationStore(() => storage);

  assert.equal(reloaded.getSnapshot().active.has(id), false);
  assert.deepEqual(
    reloaded.getSnapshot().reports[0].results.map((r) => r.status),
    ["unknown", "unknown"],
  );
  assert.equal(reloaded.start("rollback", [nodes[1]]), null);
  assert.equal(reloaded.clearNode(id, 1), true);
  assert.ok(reloaded.start("rollback", [nodes[0]]));
  assert.equal(reloaded.start("upgrade", [nodes[1]]), null);
});

test("settled reports survive reload and do not persist arbitrary server messages", () => {
  const storage = memoryStorage();
  const store = createOperationStore(() => storage);
  const id = store.start("upgrade", nodes, "v2", "stable")!;

  store.finish(
    id,
    [
      { ...nodes[0], status: "pending", message: "sensitive server response" },
      { ...nodes[1], status: "unconfirmed", message: "detail" },
    ],
    "v2.1",
  );
  const persisted = [...storage.data.values()].join();

  assert.equal(persisted.includes("sensitive server response"), false);
  const reloaded = createOperationStore(() => storage);

  assert.equal(reloaded.getSnapshot().reports[0].version, "v2");
  assert.equal(reloaded.getSnapshot().reports[0].channel, "stable");
  assert.equal(reloaded.getSnapshot().reports[0].resolvedVersion, "v2.1");
  assert.deepEqual(
    reloaded.getSnapshot().reports[0].results.map((r) => r.status),
    ["pending", "unconfirmed"],
  );
  assert.equal(reloaded.start("upgrade", nodes), null);
});

test("storage failures and malformed saved reports fail closed", () => {
  const storage = memoryStorage();
  const store = createOperationStore(() => ({
    ...storage,
    setItem: () => {
      throw Error("quota");
    },
  }));

  assert.equal(store.start("rollback", nodes), null);
  assert.equal(store.getSnapshot().available, false);
  storage.data.set("flyx-node-operations-v1", "not json");
  const bad = createOperationStore(() => storage);

  assert.equal(bad.getSnapshot().available, false);
  assert.equal(bad.start("upgrade", nodes), null);
});

test("failed result persistence leaves the original unknown lock intact", () => {
  const storage = memoryStorage();
  let fail = false;
  const store = createOperationStore(() => ({
    ...storage,
    setItem: (key, value) => {
      if (fail) throw Error("quota");
      storage.setItem(key, value);
    },
  }));
  const id = store.start("rollback", [nodes[0]])!;

  fail = true;
  store.finish(id, [{ ...nodes[0], status: "pending", message: "ok" }]);
  assert.equal(store.getSnapshot().available, false);
  const reloaded = createOperationStore(() => storage);

  assert.equal(reloaded.getSnapshot().reports[0].results[0].status, "unknown");
  assert.equal(reloaded.start("rollback", [nodes[0]]), null);
});

test("silent writes fail closed before dispatch and preserve existing locks on finish and clear", () => {
  for (const action of ["start", "finish", "clear"] as const) {
    const storage = memoryStorage();
    let silent = false;
    const store = createOperationStore(() => ({
      ...storage,
      setItem: (key, value) => {
        if (!silent) storage.setItem(key, value);
      },
    }));
    const id = action === "start" ? null : store.start("upgrade", [nodes[0]])!;

    if (action === "clear") store.finish(id!, []);
    const before = new Map(storage.data);

    silent = true;
    if (action === "start") assert.equal(store.start("rollback", nodes), null);
    if (action === "finish")
      store.finish(id!, [{ ...nodes[0], status: "pending", message: "ok" }]);
    if (action === "clear")
      assert.equal(store.clearNode(id!, nodes[0].id), false);
    assert.equal(store.getSnapshot().available, false, action);
    assert.deepEqual(storage.data, before, action);
    assert.equal(store.start("rollback", [nodes[1]]), null, action);
    if (id) {
      assert.equal(store.getSnapshot().reports[0].results[0].id, nodes[0].id);
      assert.equal(
        createOperationStore(() => storage).start("rollback", [nodes[0]]),
        null,
      );
    }
  }
});

test("external changes are never overwritten and permanently disable the affected store", () => {
  for (const action of ["start", "finish", "clear"] as const) {
    const storage = memoryStorage();
    const key = "account-a";
    const store = createOperationStore(() => storage, key);
    const id = store.start("upgrade", [nodes[0]])!;

    if (action === "clear") store.finish(id, []);
    const original = storage.getItem(key)!;
    const external = JSON.stringify([{ external: true }]);

    storage.setItem(key, external);
    if (action === "start")
      assert.equal(store.start("rollback", [nodes[1]]), null);
    if (action === "finish") store.finish(id, []);
    if (action === "clear")
      assert.equal(store.clearNode(id, nodes[0].id), false);
    assert.equal(storage.getItem(key), external, action);
    assert.equal(store.getSnapshot().available, false, action);
    assert.equal(store.getSnapshot().reports[0].results[0].id, nodes[0].id);
    storage.setItem(key, original);
    assert.equal(store.clearNode(id, nodes[0].id), false, action);
    assert.equal(store.start("rollback", [nodes[1]]), null, action);
    assert.equal(storage.getItem(key), original, action);
  }
});

test("scoped writes reject newly introduced legacy records without affecting another account", () => {
  const storage = memoryStorage();
  const a = createOperationStore(() => storage, "account-a", "legacy-a");
  const b = createOperationStore(() => storage, "account-b", "legacy-b");
  const aId = a.start("upgrade", [nodes[0]])!;
  const bId = b.start("rollback", [nodes[0]])!;
  const aBefore = storage.getItem("account-a");
  const bBefore = storage.getItem("account-b");

  storage.setItem("legacy-a", "[]");
  a.finish(aId, []);
  assert.equal(a.getSnapshot().available, false);
  assert.equal(storage.getItem("account-a"), aBefore);
  assert.equal(storage.getItem("account-b"), bBefore);
  assert.equal(b.getSnapshot().available, true);
  b.finish(bId, []);
  assert.equal(b.getSnapshot().reports[0].phase, "settled");
  assert.equal(storage.getItem("legacy-a"), "[]");
});

test("a stale store cannot overwrite another store's account-scoped record", () => {
  const storage = memoryStorage();
  const first = createOperationStore(() => storage, "account-a");
  const stale = createOperationStore(() => storage, "account-a");
  const otherAccount = createOperationStore(() => storage, "account-b");
  const id = first.start("upgrade", [nodes[0]])!;
  const durable = storage.getItem("account-a");

  assert.ok(id);
  assert.ok(otherAccount.start("rollback", [nodes[0]]));
  assert.equal(stale.start("rollback", [nodes[1]]), null);
  assert.equal(stale.getSnapshot().available, false);
  assert.equal(storage.getItem("account-a"), durable);
  assert.equal(
    createOperationStore(() => storage, "account-a").start("rollback", [
      nodes[0],
    ]),
    null,
  );
  first.finish(id, []);
  assert.equal(first.getSnapshot().available, true);
  assert.equal(otherAccount.getSnapshot().reports.length, 1);
});

test("timeouts include a margin per backend batch wave", () => {
  assert.equal(operationTimeout(1), 6 * 60_000);
  assert.equal(operationTimeout(5), 6 * 60_000);
  assert.equal(operationTimeout(6), 11 * 60_000);
  assert.equal(operationTimeout(16), 21 * 60_000);
});
