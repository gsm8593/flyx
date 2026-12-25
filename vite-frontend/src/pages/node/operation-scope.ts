// The full API base path and JWT subject identify the panel/account, never the token.
export function operationScopeKey(
  baseURL: string,
  pageURL: string,
  userId: number | null,
): string | null {
  if (
    !baseURL ||
    !Number.isSafeInteger(userId) ||
    userId === null ||
    userId <= 0
  )
    return null;
  try {
    const url = new URL(baseURL, pageURL);

    if (
      !["http:", "https:"].includes(url.protocol) ||
      url.username ||
      url.password ||
      url.search ||
      url.hash
    )
      return null;
    const base = url.origin + url.pathname.replace(/\/+$/, "");

    return `flyx-node-operations-v3:${encodeURIComponent(base)}:${userId}`;
  } catch {
    return null;
  }
}

// v2 identified only the origin, so its records cannot be assigned to a path.
export function legacyOriginScopeKey(key: string) {
  const match = /^flyx-node-operations-v3:(.+):(\d+)$/.exec(key);

  if (!match) throw new Error("Invalid operation scope");
  const url = new URL(decodeURIComponent(match[1]));

  return `flyx-node-operations-v2:${encodeURIComponent(url.origin)}:${match[2]}`;
}

// A generation invalidates old dialogs and requests even after A -> B -> A.
export function createScopeBoundary(readScope: () => string | null) {
  let scope = readScope();
  let generation = 0;

  const snapshot = () => ({ scope, generation });

  return {
    snapshot,
    refresh: () => {
      const next = readScope();

      if (next !== scope) {
        scope = next;
        generation++;
      }

      return snapshot();
    },
    isCurrent: (captured: ReturnType<typeof snapshot>) =>
      captured.scope !== null &&
      captured.scope === scope &&
      captured.generation === generation &&
      captured.scope === readScope(),
    invalidate: () => {
      generation++;
    },
  };
}

// Retain each context's in-flight requests and locks when the user switches away.
export function createScopedStores<T>(create: (key: string) => T) {
  const stores = new Map<string, T>();

  return (key: string): T => {
    if (!stores.has(key)) stores.set(key, create(key));

    return stores.get(key)!;
  };
}
