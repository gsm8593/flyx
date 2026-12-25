import { strict as assert } from "node:assert";
import { test } from "node:test";

import {
  operationResults,
  resolvedOperationVersion,
} from "./operation-results.ts";

const nodes = [
  { id: 1, name: "alpha" },
  { id: 2, name: "beta" },
  { id: 3, name: "gamma" },
];
const response = (data: unknown) => ({ code: 0, msg: "", data });

test("resolved target is read only from a successful well-formed response", () => {
  assert.equal(
    resolvedOperationVersion(response({ version: "v4.2.0", message: "ok" })),
    "v4.2.0",
  );
  assert.equal(
    resolvedOperationVersion(response({ version: "v4.2.1", results: [] })),
    "v4.2.1",
  );
  for (const input of [
    null,
    [],
    { code: -1, data: { version: "v1" } },
    response({ version: 17 }),
    response({ version: "  " }),
    response({ version: "x".repeat(257) }),
  ]) {
    assert.equal(resolvedOperationVersion(input), undefined);
  }
  assert.deepEqual(
    operationResults(nodes, "batch", { code: -1, msg: { bad: true } }).map(
      (r) => r.message,
    ),
    ["", "", ""],
  );
});

test("mixed batch reports each requested node and preserves messages", () => {
  const results = operationResults(
    nodes,
    "batch",
    response({
      results: [
        { id: 2, success: false, message: "等待服务器响应超时" },
        { id: 1, success: true, message: "restart scheduled" },
        { id: 3, success: false, message: "服务器不在线" },
      ],
    }),
  );

  assert.deepEqual(
    results.map(({ id, status, message }) => ({ id, status, message })),
    [
      { id: 1, status: "pending", message: "restart scheduled" },
      { id: 2, status: "unconfirmed", message: "等待服务器响应超时" },
      { id: 3, status: "unconfirmed", message: "服务器不在线" },
    ],
  );
});

test("marked nonzero batch preserves accepted and rejected outcomes without claiming success", () => {
  const res = {
    code: -2,
    msg: "partial",
    data: {
      kind: "node_upgrade_batch_results_v1",
      version: "v1",
      results: [
        { id: 1, success: true, message: "scheduled" },
        {
          id: 2,
          success: false,
          message: "policy disabled",
          reason: "remote_agent_updates_disabled",
        },
        { id: 3, success: false, message: "timeout" },
      ],
    },
  };

  assert.deepEqual(
    operationResults(nodes, "batch", res).map(({ status, message }) => [
      status,
      message,
    ]),
    [
      ["pending", "scheduled"],
      ["unconfirmed", "policy disabled"],
      ["unconfirmed", "timeout"],
    ],
  );
  assert.equal(resolvedOperationVersion(res), "v1");
  assert.equal(
    operationResults([nodes[0]], "single", res)[0].status,
    "unknown",
  );
});

test("unmarked or malformed nonzero results cannot imply acceptance", () => {
  const item = { id: 1, success: true, message: "scheduled" };

  for (const res of [
    { code: -2, data: { results: [item] } },
    {
      code: -1,
      data: { kind: "node_upgrade_batch_results_v1", results: [item] },
    },
    { code: -2, data: { kind: "node_upgrade_batch_results_v1", results: {} } },
    { data: { kind: "node_upgrade_batch_results_v1", results: [item] } },
  ])
    assert.equal(
      operationResults([nodes[0]], "batch", res)[0].status,
      "unknown",
    );
  const malformed = {
    code: -2,
    data: { kind: "node_upgrade_batch_results_v1", results: [item, item] },
  };

  assert.equal(
    operationResults([nodes[0]], "batch", malformed)[0].status,
    "unknown",
  );
});

test("single upgrade and rollback acknowledgements remain pending", () => {
  for (const message of ["upgrade scheduled", "rollback scheduled"]) {
    assert.equal(
      operationResults([nodes[0]], "single", response({ message }))[0].status,
      "pending",
    );
  }
});

test("nonzero responses, network exceptions and backend timeouts are unknown", () => {
  for (const res of [
    undefined,
    { code: -1, msg: "Network Error", data: null },
    { code: -2, msg: "等待服务器响应超时", data: null },
  ]) {
    assert.deepEqual(
      operationResults(nodes, "batch", res).map((r) => r.status),
      ["unknown", "unknown", "unknown"],
    );
  }
});

test("missing, malformed, duplicate and unrequested batch records cannot imply acceptance", () => {
  const result = operationResults(
    nodes,
    "batch",
    response({
      results: [
        { id: 1, success: true, message: "ok" },
        { id: 1, success: true, message: "duplicate" },
        { id: 2, success: "true", message: "invalid" },
        { id: 42, success: true, message: "other" },
      ],
    }),
  );

  assert.deepEqual(
    result.map((r) => r.status),
    ["unknown", "unknown", "unknown"],
  );
  assert.equal(
    operationResults([nodes[0]], "batch", response({ message: "ok" }))[0]
      .status,
    "unknown",
  );
  assert.equal(
    operationResults([nodes[0]], "single", response(null))[0].status,
    "unknown",
  );
});

test("batch can report all rejected or all accepted without conflating outcomes", () => {
  for (const success of [false, true]) {
    const records = nodes.map(({ id }) => ({
      id,
      success,
      message: success ? "accepted" : "rejected",
    }));

    assert.deepEqual(
      operationResults(nodes, "batch", response({ results: records })).map(
        (r) => r.status,
      ),
      nodes.map(() => (success ? "pending" : "unconfirmed")),
    );
  }
});
