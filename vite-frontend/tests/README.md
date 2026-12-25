# Browser context-safety regressions

## Automated gate

From `vite-frontend`, install with `pnpm install --frozen-lockfile`, then run `node tests/run-browser-safety.mjs` (Node 24 and Chrome/Chromium required; set `CHROME_BIN` to its executable if needed). The separate `.github/workflows/frontend-browser-safety.yml` installs pinned Chrome for Testing and runs the same command on pushes and pull requests. This standalone workflow does **not** gate the release workflow or image publication unless repository protection or release dependencies are separately configured.

The runner starts Vite on a randomly allocated `127.0.0.1` port, uses a new temporary Chrome profile and process for each suite, blocks non-origin page requests, rejects unmocked WebSockets, and cleans up the processes, profiles and server on ordinary completion, failure or SIGTERM/SIGINT. Forced termination can leave temporary files; Chrome may also leave its own temporary socket directories after a signal. The existing fixtures provide mocked Axios/socket transport; no backend, credentials, production data, or public server are used. Linux root runs necessarily disable Chrome's sandbox; prefer an unprivileged user. CDP request filtering and DNS rules are defense-in-depth, not an OS-level network sandbox: use a disposable isolated runner/network for stronger guarantees. Chrome installation and dependency installation in CI require network access.

All ten suites must complete. The seven scenario-array suites must return the exact ordered names and counts listed independently in the runner; three single-result suites count as one aggregate each and must return their exact success markers. Explicit skip/todo reports, any unexpected return, missing case, failure, timeout, missing browser or unexpected page request fail the command. No suite selector or skip option is accepted. A normal completion matches 72 case reports, including the kernel pending reload aggregate. These are **fixture-reported results**, not independently verified assertion coverage: a broken or dishonest fixture can return the expected names without running checks, and an unreported skip cannot be detected by this protocol.

Run `node tests/test-browser-safety-mutations.mjs` to exercise real Chrome against a disposable copy: skip and todo reports, a missing case, a wrong name with unchanged count, and deliberately failing assertions in the context and transition fixtures must all fail for the expected reason. These targeted mutations provide evidence that those paths are sensitive to the tested faults, not proof of complete coverage. The test copies source and fixtures under `TMPDIR`, symlinks the existing `node_modules`, and removes only its own temporary copy.

## Manual runs

Run only against a disposable local origin and a fresh browser profile: the fixture replaces the session and intercepts Axios/WebSocket traffic.

1. From `vite-frontend`, run `pnpm exec vite --host 127.0.0.1 --port 4179 --strictPort`.
2. Open `http://127.0.0.1:4179/tests/context-safety.html`. In the developer console, run `await window.runContextSafetyTests()`. It throws on failure and returns scenario names on success.
3. Open `http://127.0.0.1:4179/tests/context-safety.html?hub` in a fresh page and run `await window.runNodeHubSafetyTest()`.
4. Open the same `?hub` fixture in a fresh page and run `await window.runKernelSafetyTests()` for rendered install, removal and control context switches and delayed responses. Each positive case checks that an in-flight or unresolved operation blocks a conflicting restart, then uses the rendered independent-verification action and confirms its prompt after the simulated request settles.
5. Open the fixture with `?transition` and run `await window.runInboundTransitionTests()` for the actual inbound-to-node install handoff, stale clicks and route rejection.
6. In fresh `?transition` pages, run `await window.runInboundMutationTests()` and `await window.runInboundReverseTests()` for rendered inbound mutations, delayed recovery, and reverse route origin checks. Keep the browser tab visible so timer throttling does not delay the tests.
7. In fresh `?transition` pages, run `await window.runRelayContextTests()` for rule and tunnel mutations, stale account/panel A–B–A clicks, late delete replies, and recovery polling; run `await window.runRelayRouteTests()` for node-to-relay handoffs.

8. Open `http://127.0.0.1:4179/tests/tunnel-monitor-safety.html` in a fresh page and run `await window.runTunnelMonitorSafetyTests()` for delayed list/detail errors across account A–B–A, a current error toast, and secure-randomness failure and recovery.

These use real rendered components and simulated transports, not a backend. Other node dialogs, inbound child dialogs, real WebViews, and concurrent tabs are not exhaustively covered. Requests dispatched before a switch may still complete in their original context.

Kernel operations use pending records scoped to the current tab, panel and account. These do not lock other accounts, sessions, tabs, devices, or backend writers; independently verify outcomes before clearing a record. The fixture accepts the verification prompt for its simulated operations; this does not verify a real node.
