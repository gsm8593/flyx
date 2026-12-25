// This is a per-tab warning/duplicate guard, not a backend or cross-tab lock.
export type KernelAction =
  | "install"
  | "start"
  | "stop"
  | "restart"
  | "remove"
  | "force-remove";
export interface KernelPending {
  id: string;
  nodeId: number;
  kernelType: string;
  action: KernelAction;
  startedAt: string;
}
type StorageLike = Pick<Storage, "getItem" | "setItem">;

export function createKernelPendingStore(
  getStorage: () => StorageLike,
  key: string,
) {
  let records: KernelPending[] = [];
  let raw: string | null = null;
  let available = true;
  let serial = 0;
  const active = new Set<string>();
  const listeners = new Set<() => void>();
  let snapshot: {
    records: KernelPending[];
    active: Set<string>;
    available: boolean;
  };
  const publish = () => {
    snapshot = { records, active: new Set(active), available };
    listeners.forEach((listener) => listener());
  };

  try {
    raw = getStorage().getItem(key);
    if (raw !== null) {
      const parsed: unknown = JSON.parse(raw);

      if (
        !Array.isArray(parsed) ||
        !parsed.every(
          (r) =>
            r &&
            typeof r.id === "string" &&
            r.id.length > 0 &&
            Number.isSafeInteger(r.nodeId) &&
            r.nodeId > 0 &&
            typeof r.kernelType === "string" &&
            r.kernelType.length > 0 &&
            [
              "install",
              "start",
              "stop",
              "restart",
              "remove",
              "force-remove",
            ].includes(r.action) &&
            typeof r.startedAt === "string",
        )
      )
        throw new Error("Invalid records");
      if (
        new Set(parsed.map((r) => r.id)).size !== parsed.length ||
        new Set(parsed.map((r) => JSON.stringify([r.nodeId, r.kernelType])))
          .size !== parsed.length
      )
        throw new Error("Duplicate records");
      records = parsed;
    }
  } catch {
    available = false;
  }
  publish();
  const save = (next: KernelPending[]) => {
    if (!available) return false;
    try {
      const storage = getStorage();

      if (storage.getItem(key) !== raw)
        throw new Error("Pending records changed");
      const value = JSON.stringify(next);

      storage.setItem(key, value);
      if (storage.getItem(key) !== value)
        throw new Error("Pending records not persisted");
      raw = value;
      records = next;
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
    start: (nodeId: number, kernelType: string, action: KernelAction) => {
      if (
        !available ||
        !Number.isSafeInteger(nodeId) ||
        nodeId <= 0 ||
        !kernelType ||
        records.some((r) => r.nodeId === nodeId && r.kernelType === kernelType)
      )
        return null;
      let id: string;

      do {
        id = `${Date.now()}-${serial++}`;
      } while (records.some((r) => r.id === id));
      if (
        !save([
          ...records,
          {
            id,
            nodeId,
            kernelType,
            action,
            startedAt: new Date().toISOString(),
          },
        ])
      )
        return null;
      active.add(id);
      publish();

      return id;
    },
    // Any response, rejection or timeout remains unverified. Keep the durable record.
    finish: (id: string) => {
      active.delete(id);
      publish();
    },
    clearVerified: (id: string) => {
      if (active.has(id) || !records.some((r) => r.id === id)) return false;

      return save(records.filter((r) => r.id !== id));
    },
  };
}

const stores = new Map<string, ReturnType<typeof createKernelPendingStore>>();

export function kernelPendingStore(scope: string) {
  if (!stores.has(scope))
    stores.set(
      scope,
      createKernelPendingStore(
        () => window.sessionStorage,
        `flyx-kernel-pending-v1:${scope}`,
      ),
    );

  return stores.get(scope)!;
}
