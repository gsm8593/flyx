import React from "react";
import { createRoot } from "react-dom/client";
import axios from "axios";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";

import Network, { reinitializeBaseURL } from "../src/api/network";
import { writeLoginSession } from "../src/utils/session";
import { NodeContextBoundary } from "../src/pages/node/context-boundary";
import { MonitorView } from "../src/pages/node/monitor-view";
import NodeHubPage from "../src/pages/node-hub";
import InboundPage from "../src/pages/inbound";
import RelayPage from "../src/pages/relay";
import fixtures from "./synthetic-fixtures.json";

// Manual browser regression fixture. All transport is intercepted locally.
// Keep WebSocket reconnects inside the fixture as well.
class FixtureSocket {
  static OPEN = 1;
  static CONNECTING = 0;
  readyState = 0;
  close() {
    this.readyState = 3;
  }
}
window.WebSocket = FixtureSocket as unknown as typeof WebSocket;
const token = (id: number) =>
  `fixture.${btoa(JSON.stringify({ sub: String(id), exp: 4102444800 }))}.fixture`;
const login = (id: number) =>
  writeLoginSession({ token: token(id), role_id: 0, name: `account-${id}` });
const requests: string[] = [];
let delayed: (() => void) | undefined;
let delayServices = false;
let reject401 = false;
let delayKernel = "";
let kernelDelayed: (() => void) | undefined;
let noKernels = false;
let inboundFixture = false;
let dropSplit = false;
let relayFixture = false;
let dropForward = false;
let failForwardDelete = false;
axios.defaults.adapter = (config) => {
  const url = String(config.url);
  requests.push(url);
  const response = (data: unknown) => ({
    data,
    status: 200,
    statusText: "OK",
    headers: {},
    config,
  });
  if (inboundFixture && url === "/inbound/list")
    return Promise.resolve(response({ code: 0, msg: "", data: fixtures.admin["inbound/list"][0].res.data.slice(0, 2) }));
  if (inboundFixture && url === "/inbound/import")
    return Promise.resolve(response({ code: 0, msg: "", data: { created: [99], errors: [] } }));
  if (inboundFixture && url === "/inbound/split" && dropSplit)
    return Promise.reject({ isAxiosError: true, code: "ERR_NETWORK", message: "Network Error" });
  if (relayFixture && url === "/forward/create" && dropForward)
    return Promise.reject({ isAxiosError: true, code: "ERR_NETWORK", message: "Network Error" });
  if (url === delayKernel) {
    delayKernel = "";
    return new Promise((resolve) => {
      kernelDelayed = () => resolve(response({ code: failForwardDelete && url === "/forward/delete" ? 1 : 0, msg: "fixture failure", data: [] }));
    });
  }
  if (relayFixture && url === "/tunnel/delete-preview") {
    const payload = typeof config.data === "string" ? JSON.parse(config.data) : config.data;
    const tunnel = fixtures.admin["tunnel/list"][0].res.data.find((item) => item.id === payload.id);
    if (!tunnel) throw new Error(`Unknown fixture tunnel: ${payload.id}`);
    const forwards = fixtures.admin["forward/list"][0].res.data.filter((item) => item.tunnelId === tunnel.id);
    return Promise.resolve(response({ code: 0, msg: "", data: {
      tunnelId: tunnel.id, tunnelName: tunnel.name, forwardCount: forwards.length, sampleForwards: forwards,
    } }));
  }
  if (relayFixture && ["/forward/list", "/tunnel/list", "/tunnel/user/tunnel"].includes(url))
    return Promise.resolve(response((fixtures.admin as any)[url.slice(1)][0].res));
  if (url === "/kernel/capabilities")
    return Promise.resolve(
      response({
        code: 0,
        msg: "",
        data: {
          defaults: { ssMethod: "aes-128-gcm" },
          ssMethods: [],
          kernels: [
            {
              type: "xray",
              name: "Fixture Xray",
              implemented: true,
              versions: ["1.0"],
            },
          ],
        },
      }),
    );
  if (url === "/kernel/list")
    return Promise.resolve(
      response({
        code: 0,
        msg: "",
        data: [
          {
            id: 19,
            nodeId: 1,
            nodeName: "Fixture node",
            kernelType: noKernels ? "other" : "xray",
            enabled: true,
            nodeOnline: true,
            status: "running",
            synced: true,
            inboundCount: 0,
            version: "1.0",
          },
        ],
      }),
    );
  if (url === "/node/list")
    return Promise.resolve(response(fixtures.admin["node/list"][0].res));
  if (url === "/test-401")
    return new Promise((resolve, reject) => {
      delayed = () =>
        reject401
          ? reject({ isAxiosError: true, response: { status: 401 } })
          : resolve(
              response({ code: 401, msg: "未登录或token已过期", data: null }),
            );
    });
  if (url === "/monitor/services" && delayServices)
    return new Promise((resolve) => {
      delayed = () =>
        resolve(
          response({
            code: 0,
            msg: "",
            data: [
              {
                id: 77,
                name: "STALE-MONITOR",
                type: "tcp",
                target: "localhost:80",
                nodeId: 1,
                intervalSec: 60,
                timeoutSec: 5,
                enabled: 1,
              },
            ],
          }),
        );
    });
  return Promise.resolve(
    response({
      code: 0,
      msg: "",
      data: url.includes("limits")
        ? {
            minIntervalSec: 10,
            defaultIntervalSec: 60,
            defaultTimeoutSec: 5,
            minTimeoutSec: 1,
            maxTimeoutSec: 60,
          }
        : [],
    }),
  );
};

const root = createRoot(document.getElementById("root")!);
let showMonitor: (value: boolean) => void = () => {};
function Fixture() {
  if (location.search.includes("transition"))
    return <MemoryRouter initialEntries={["/inbound"]}><TransitionRoutes /></MemoryRouter>;
  if (location.search.includes("hub"))
    return (
      <MemoryRouter>
        <NodeHubPage />
      </MemoryRouter>
    );
  return (
    <MemoryRouter>
      <NodeContextBoundary>
        {(current) => <MonitorFixture current={current} />}
      </NodeContextBoundary>
    </MemoryRouter>
  );
}
let capturedRoute: unknown;
let capturedInboundRoute: unknown;
let capturedRelayRoute: unknown;
let navigateFixture: (path: string, state?: unknown) => void = () => {};
function TransitionRoutes() {
  const location = useLocation();
  const navigate = useNavigate();
  navigateFixture = (path, state) => navigate(path, { state });
  if (location.pathname === "/node" && location.state) capturedRoute = location.state;
  if (location.pathname === "/inbound" && location.state) capturedInboundRoute = location.state;
  if (location.pathname === "/relay" && location.state) capturedRelayRoute = location.state;
  return <Routes><Route path="/inbound" element={<InboundPage />} /><Route path="/node" element={<NodeHubPage />} /><Route path="/relay" element={<RelayPage />} /></Routes>;
}
function MonitorFixture({ current }: { current: () => boolean }) {
  const [open, setOpen] = React.useState(false);
  showMonitor = setOpen;
  return (
    <>
      <button onClick={() => setOpen(true)}>Open monitor</button>
      {open && (
        <MonitorView
          contextCurrent={current}
          focusNodeId={1}
          nodeMap={
            new Map([
              [1, { id: 1, name: "Test node", connectionStatus: "online" }],
            ])
          }
          onBack={() => setOpen(false)}
        />
      )}
    </>
  );
}
root.render(<Fixture />);
Object.assign(window, {
  fixture: {
    login,
    noKernels: (value: boolean) => { noKernels = value; },
    inboundFixture: (value: boolean) => { inboundFixture = value; },
    dropSplit: (value: boolean) => { dropSplit = value; },
    relayFixture: (value: boolean) => { relayFixture = value; },
    dropForward: (value: boolean) => { dropForward = value; },
    failForwardDelete: (value: boolean) => { failForwardDelete = value; },
    navigate: (path: string, state?: unknown) => navigateFixture(path, state),
    captured: () => capturedRoute,
    capturedInbound: () => capturedInboundRoute,
    capturedRelay: () => capturedRelayRoute,
    requests,
    open: () => showMonitor(true),
    delayServices: (value: boolean) => {
      delayServices = value;
    },
    reject401: (value: boolean) => {
      reject401 = value;
    },
    delayKernel: (url: string) => {
      delayKernel = url;
    },
    resolveKernel: () => {
      if (!kernelDelayed) throw Error("No delayed kernel request");
      const done = kernelDelayed;
      kernelDelayed = undefined;
      done();
    },
    panel: (name: string) => {
      (window as any).JsInterface = {
        getPanelAddresses: (callback: string) =>
          (window as any)[callback]([
            { address: `http://fixture-${name}`, inx: true },
          ]),
      };
      reinitializeBaseURL();
    },
    resolve: () => {
      if (!delayed) throw Error("No delayed request");
      const done = delayed;
      delayed = undefined;
      done();
    },
    request401: () => Network.get("/test-401"),
    token,
    root,
  },
});
