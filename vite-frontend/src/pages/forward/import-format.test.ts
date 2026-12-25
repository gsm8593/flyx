import test from "node:test";
import assert from "node:assert/strict";

import {
  convertNyItemToForwardInput,
  parseNyFormatData,
} from "./import-format.ts";

test("parseNyFormatData parses concatenated ny JSON objects", () => {
  const input =
    '{"dest":["192.0.2.11:20224"],"listen_port":20224,"name":"fictional-test-node-alpha"}{"dest":["198.51.100.12:41034"],"listen_port":41034,"name":"fictional-test-node-beta"}';

  const result = parseNyFormatData(input);

  assert.equal(result.length, 2);
  assert.equal(result[0].error, undefined);
  assert.equal(result[1].error, undefined);
  assert.deepEqual(result[0].parsed?.dest, ["192.0.2.11:20224"]);
  assert.equal(result[0].parsed?.listen_port, 20224);
  assert.equal(result[1].parsed?.name, "fictional-test-node-beta");
});

test("parseNyFormatData parses newline-separated ny JSON objects", () => {
  const input = [
    '{"dest":["192.0.2.1:1000","192.0.2.2:2000"],"listen_port":3000,"name":"A"}',
    '{"dest":["192.0.2.3:4000"],"listen_port":5000,"name":"B"}',
  ].join("\n");

  const result = parseNyFormatData(input);

  assert.equal(result.length, 2);
  assert.equal(result[0].error, undefined);
  assert.equal(result[1].error, undefined);
  assert.deepEqual(result[0].parsed?.dest, ["192.0.2.1:1000", "192.0.2.2:2000"]);
  assert.equal(result[0].parsed?.listen_port, 3000);
});

test("parseNyFormatData returns validation errors for invalid fields", () => {
  const input =
    '{"dest":[],"listen_port":0,"name":""}{"dest":["bad-address"],"listen_port":80,"name":"ok"}';

  const result = parseNyFormatData(input);

  assert.equal(result.length, 2);
  assert.match(result[0].error || "", /dest数组为空|listen_port|name/);
  assert.match(result[1].error || "", /目标地址格式错误/);
});

test("parseNyFormatData allows missing listen_port for auto assignment", () => {
  const input = '{"dest":["192.0.2.1:1000"],"name":"No Port"}';

  const result = parseNyFormatData(input);

  assert.equal(result.length, 1);
  assert.equal(result[0].error, undefined);
  assert.equal(result[0].parsed?.listen_port, null);
});

test("parseNyFormatData supports ny alias fields", () => {
  const input =
    '{"dst":["192.0.2.2:2000"],"listenPort":"3000","forward_name":"Alias A"}\n{"target":"192.0.2.3:4000,192.0.2.4:5000","port":6000,"forwardName":"Alias B"}';

  const result = parseNyFormatData(input);

  assert.equal(result.length, 2);
  assert.equal(result[0].error, undefined);
  assert.equal(result[1].error, undefined);
  assert.deepEqual(result[0].parsed?.dest, ["192.0.2.2:2000"]);
  assert.equal(result[0].parsed?.listen_port, 3000);
  assert.equal(result[0].parsed?.name, "Alias A");
  assert.deepEqual(result[1].parsed?.dest, ["192.0.2.3:4000", "192.0.2.4:5000"]);
  assert.equal(result[1].parsed?.listen_port, 6000);
  assert.equal(result[1].parsed?.name, "Alias B");
});

test("convertNyItemToForwardInput maps ny fields correctly", () => {
  const mapped = convertNyItemToForwardInput({
    dest: ["192.0.2.1:1111", "192.0.2.2:2222"],
    listen_port: 3333,
    name: "  Forward Name  ",
  });

  assert.deepEqual(mapped, {
    name: "Forward Name",
    inPort: 3333,
    remoteAddr: "192.0.2.1:1111,192.0.2.2:2222",
    strategy: "fifo",
  });
});

test("convertNyItemToForwardInput keeps null inPort for auto assignment", () => {
  const mapped = convertNyItemToForwardInput({
    dest: ["192.0.2.1:1111"],
    listen_port: null,
    name: "No Port",
  });

  assert.deepEqual(mapped, {
    name: "No Port",
    inPort: null,
    remoteAddr: "192.0.2.1:1111",
    strategy: "fifo",
  });
});
