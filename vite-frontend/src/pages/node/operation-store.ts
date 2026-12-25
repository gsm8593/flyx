import type { OperationNode, OperationResult } from "./operation-results";

export interface OperationReport {
  id: string;
  action: "upgrade" | "rollback";
  startedAt: string;
  version: string;
  channel: string;
  resolvedVersion?: string;
  phase: "dispatching" | "settled";
  results: OperationResult[];
}

type StorageLike = Pick<Storage, "getItem" | "setItem">;
const KEY = "flyx-node-operations-v1";

// No server messages, credentials, or request bodies are stored. A saved
// dispatching record is unknown unless this JS runtime still owns the request.
export function createOperationStore(
  getStorage: () => StorageLike,
  key = KEY,
  legacyKey?: string,
) {
  let reports: OperationReport[] = [];
  let raw: string | null = null;
  let available = true;
  let sequence = 0;
  const active = new Set<string>();
  const listeners = new Set<() => void>();
  let snapshot: {
    reports: OperationReport[];
    available: boolean;
    active: Set<string>;
  };
  const publish = () => {
    snapshot = { reports, available, active: new Set(active) };
    listeners.forEach((listener) => listener());
  };

  try {
    const storage = getStorage();

    // Unscoped older records cannot safely be attributed to any account/panel.
    if (key !== KEY && storage.getItem(KEY) !== null)
      throw new Error("Unscoped operation records require manual review");
    if (legacyKey && storage.getItem(legacyKey) !== null)
      throw new Error("Origin-only operation records require manual review");
    raw = storage.getItem(key);

    if (raw !== null) {
      const parsed: unknown = JSON.parse(raw);

      if (
        !Array.isArray(parsed) ||
        !parsed.every(
          (r: OperationReport) =>
            r &&
            typeof r.id === "string" &&
            (r.action === "upgrade" || r.action === "rollback") &&
            typeof r.startedAt === "string" &&
            typeof r.version === "string" &&
            typeof r.channel === "string" &&
            (r.resolvedVersion === undefined ||
              (typeof r.resolvedVersion === "string" &&
                r.resolvedVersion.trim().length > 0 &&
                r.resolvedVersion.length <= 256)) &&
            (r.phase === "dispatching" || r.phase === "settled") &&
            Array.isArray(r.results) &&
            r.results.length > 0 &&
            r.results.every(
              (n) =>
                n &&
                Number.isSafeInteger(n.id) &&
                typeof n.name === "string" &&
                (n.status === "unknown" ||
                  n.status === "pending" ||
                  n.status === "unconfirmed") &&
                typeof n.message === "string",
            ),
        )
      )
        throw new Error("Invalid operation storage");
      reports = parsed;
    }
  } catch {
    available = false;
  }
  publish();
  const save = (next: OperationReport[]) => {
    if (!available) return false;
    try {
      const storage = getStorage();

      // Detect changes since this instance loaded or last saved; Web Storage
      // provides no atomic compare-and-swap or cross-tab/backend lock.
      if (
        (key !== KEY && storage.getItem(KEY) !== null) ||
        (legacyKey && storage.getItem(legacyKey) !== null) ||
        storage.getItem(key) !== raw
      )
        throw new Error("Operation records changed");
      const value = JSON.stringify(
        next.map((r) => ({
          ...r,
          results: r.results.map((n) => ({ ...n, message: "" })),
        })),
      );

      storage.setItem(key, value);
      if (storage.getItem(key) !== value)
        throw new Error("Operation records not persisted");
      raw = value;
      reports = next;
      publish();

      return true;
    } catch {
      available = false;
      publish();

      return false;
    }
  };

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener: () => void) => {
      listeners.add(listener);

      return () => {
        listeners.delete(listener);
      };
    },
    start: (
      action: OperationReport["action"],
      nodes: OperationNode[],
      version = "",
      channel = "",
    ) => {
      if (
        !available ||
        nodes.length === 0 ||
        nodes.some((node) =>
          reports.some((r) => r.results.some((n) => n.id === node.id)),
        )
      )
        return null;
      let id: string;

      do {
        id = `${Date.now()}-${sequence++}`;
      } while (reports.some((report) => report.id === id));
      const report: OperationReport = {
        id,
        action,
        startedAt: new Date().toISOString(),
        version,
        channel,
        phase: "dispatching",
        results: nodes.map(({ id: nodeId, name }) => ({
          id: nodeId,
          name,
          status: "unknown",
          message: "",
        })),
      };

      if (!save([...reports, report])) return null;
      active.add(id);
      publish();

      return id;
    },
    finish: (
      id: string,
      results: OperationResult[],
      resolvedVersion?: string,
    ) => {
      const next = reports.map((r) =>
        r.id === id
          ? {
              ...r,
              ...(r.action === "upgrade" && resolvedVersion
                ? { resolvedVersion }
                : {}),
              phase: "settled" as const,
              results: r.results.map((node) => {
                const match = results.find((n) => n.id === node.id);

                return {
                  ...node,
                  status: match?.status ?? "unknown",
                  message: match?.message ?? "",
                };
              }),
            }
          : r,
      );

      save(next);
      active.delete(id);
      publish();
    },
    clearNode: (reportId: string, nodeId: number) => {
      if (active.has(reportId)) return false;

      return save(
        reports.flatMap((r) => {
          if (r.id !== reportId) return [r];
          const results = r.results.filter((n) => n.id !== nodeId);

          return results.length ? [{ ...r, results }] : [];
        }),
      );
    },
  };
}

export function operationTimeout(nodeCount: number) {
  return (5 * Math.max(1, Math.ceil(nodeCount / 5)) + 1) * 60_000;
}
