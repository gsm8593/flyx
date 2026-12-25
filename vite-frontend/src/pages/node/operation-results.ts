export interface OperationNode {
  id: number;
  name: string;
}

export interface OperationResult extends OperationNode {
  status: "pending" | "unconfirmed" | "unknown";
  message: string;
}

function record(value: unknown): Record<string, unknown> | null {
  return value !== null && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

export function resolvedOperationVersion(
  response: unknown,
): string | undefined {
  const envelope = record(response);
  const candidate = record(envelope?.data);
  const data =
    envelope?.code === 0 ||
    (envelope?.code === -2 &&
      candidate?.kind === "node_upgrade_batch_results_v1" &&
      Array.isArray(candidate.results))
      ? candidate
      : null;
  const version = data?.version;

  return typeof version === "string" && version.trim() && version.length <= 256
    ? version.trim()
    : undefined;
}

/** The panel's failure messages can represent a rejection, a timeout, or a
 * broken connection after dispatch. Never infer that a failed response means
 * that the operation did not run. */
export function operationResults(
  nodes: OperationNode[],
  mode: "single" | "batch",
  response?: unknown,
): OperationResult[] {
  const unknown = (node: OperationNode, message = ""): OperationResult => ({
    ...node,
    status: "unknown",
    message,
  });

  const envelope = record(response);

  const payload = record(envelope?.data);
  const isBatchPartial =
    mode === "batch" &&
    envelope?.code === -2 &&
    payload?.kind === "node_upgrade_batch_results_v1" &&
    Array.isArray(payload.results);

  if (!envelope || (envelope.code !== 0 && !isBatchPartial)) {
    const message = typeof envelope?.msg === "string" ? envelope.msg : "";

    return nodes.map((node) => unknown(node, message));
  }

  if (!payload) return nodes.map((node) => unknown(node));

  // Current single-node endpoints return {message}; batch returns {results}.
  if (mode === "single" && !("results" in payload)) {
    if (nodes.length === 1 && typeof payload.message === "string") {
      return [{ ...nodes[0], status: "pending", message: payload.message }];
    }

    return nodes.map((node) => unknown(node));
  }

  if (!Array.isArray(payload.results))
    return nodes.map((node) => unknown(node));

  return nodes.map((node) => {
    const matches = (payload.results as unknown[]).filter(
      (item) =>
        item &&
        typeof item === "object" &&
        (item as Record<string, unknown>).id === node.id,
    );

    if (matches.length !== 1) return unknown(node);
    const item = matches[0] as Record<string, unknown>;

    if (typeof item.success !== "boolean" || typeof item.message !== "string")
      return unknown(node);

    return {
      ...node,
      status: item.success ? "pending" : "unconfirmed",
      message: item.message,
    };
  });
}
