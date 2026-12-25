import { strict as assert } from "node:assert";
import { test } from "node:test";

import {
  operationScopeKey,
  createScopedStores,
  createScopeBoundary,
  legacyOriginScopeKey,
} from "./operation-scope.ts";
import { createOperationStore } from "./operation-store.ts";

const key = (base: string, id: number | null) =>
  operationScopeKey(base, "https://ui.example/page", id);

test("scope uses normalized full API base path and account, not a token", () => {
  assert.equal(key("/api/v1/", 1), key("https://ui.example/api/v1/", 1));
  assert.equal(
    key("https://UI.example:443/one/../api/v1", 1),
    key("/api/v1/", 1),
  );
  assert.notEqual(key("/panel-a/api/v1/", 1), key("/panel-b/api/v1/", 1));
  assert.notEqual(key("/api/v1/", 1), key("/api/v1/", 2));
  assert.notEqual(key("/api/v1/", 1), key("https://other.example/api/v1/", 1));
  for (const [url, id] of [
    ["", 1],
    ["https://user:password@example.com", 1],
    ["/api", null],
    ["/api", NaN],
    ["/api?key=value", 1],
    ["/api#fragment", 1],
  ] as const)
    assert.equal(key(url, id), null);
});

test("origin-only v2 locks cannot be silently lost when paths become scoped", () => {
  const a = key("/panel-a/api/v1/", 1)!;
  const b = key("/panel-b/api/v1/", 1)!;
  const legacyKey = legacyOriginScopeKey(a);
  const data = new Map([[legacyKey, "[]"]]);
  const storage = {
    getItem: (k: string) => data.get(k) ?? null,
    setItem: (k: string, v: string) => {
      data.set(k, v);
    },
  };

  for (const scope of [a, b]) {
    assert.equal(legacyOriginScopeKey(scope), legacyKey);
    const store = createOperationStore(
      () => storage,
      scope,
      legacyOriginScopeKey(scope),
    );

    assert.equal(store.getSnapshot().available, false);
    assert.equal(store.start("rollback", [{ id: 1, name: "old node" }]), null);
  }
  assert.equal(data.get(legacyKey), "[]");
});

test("each node dialog and selection becomes unusable on panel or account switch", () => {
  for (const replacement of [
    key("/panel-b/api/v1/", 1)!,
    key("/panel-a/api/v1/", 2)!,
  ]) {
    for (const dialog of [
      "edit",
      "add",
      "delete",
      "batch delete",
      "single upgrade",
      "batch upgrade",
      "rollback",
      "billing",
      "tune",
      "port mux",
      "latency targets",
      "install command",
    ]) {
      let current = key("/panel-a/api/v1/", 1);
      const boundary = createScopeBoundary(() => current);
      const opened = boundary.snapshot();
      const calls: string[] = [];
      const confirm = () => {
        if (boundary.isCurrent(opened)) calls.push(dialog);
      };

      current = replacement;
      confirm(); // even before React handles the scope event
      boundary.refresh();
      confirm();
      current = opened.scope;
      boundary.refresh();
      confirm();
      assert.deepEqual(calls, [], dialog);
      assert.equal(boundary.isCurrent(boundary.snapshot()), true);
    }
  }
});

test("late node-list and dialog fetches are rejected across A -> B -> A", async () => {
  let current = key("/panel-a/api/v1/", 1);
  const boundary = createScopeBoundary(() => current);
  const original = boundary.snapshot();
  let resolve!: (value: string) => void;
  const pending = new Promise<string>((r) => {
    resolve = r;
  });
  const accepted: string[] = [];
  const fetch = async () => {
    const data = await pending;

    if (boundary.isCurrent(original)) accepted.push(data);
  };
  const requests = [fetch(), fetch(), fetch()];

  current = key("/panel-b/api/v1/", 1);
  boundary.refresh();
  current = original.scope;
  boundary.refresh();
  resolve("old node list / install command / releases");
  await Promise.all(requests);
  assert.deepEqual(accepted, []);
});

test("switch and return retain outstanding locks; legacy records fail closed", () => {
  const data = new Map<string, string>();
  const storage = {
    getItem: (k: string) => data.get(k) ?? null,
    setItem: (k: string, v: string) => {
      data.set(k, v);
    },
  };
  const stores = createScopedStores((k) =>
    createOperationStore(() => storage, k),
  );
  const a = key("/api/v1/", 1)!;
  const b = key("/api/v1/", 2)!;
  const node = { id: 1, name: "server" };
  const id = stores(a).start("upgrade", [node])!;

  assert.ok(id);
  assert.ok(stores(b).start("rollback", [node]));
  assert.equal(stores(a).start("rollback", [node]), null);
  assert.equal(stores(a).getSnapshot().active.has(id), true);
  assert.equal(
    createOperationStore(() => storage, a).start("rollback", [node]),
    null,
  );
  data.set("flyx-node-operations-v1", "[]");
  const legacy = createOperationStore(
    () => storage,
    key("https://other.example", 1)!,
  );

  assert.equal(legacy.getSnapshot().available, false);
  assert.equal(data.get("flyx-node-operations-v1"), "[]");
});
