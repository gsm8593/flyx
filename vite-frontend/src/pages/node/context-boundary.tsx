import {
  Fragment,
  type ReactNode,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import axios from "axios";

import {
  createScopeBoundary,
  operationScopeKey,
} from "@/pages/node/operation-scope";
import { getToken, SESSION_UPDATED_EVENT } from "@/utils/session";
import { getUserIdFromToken } from "@/utils/jwt";
import { useI18n } from "@/i18n";

function currentOperationScope() {
  try {
    const token = getToken();

    return operationScopeKey(
      axios.defaults.baseURL || "",
      window.location.href,
      token ? getUserIdFromToken(token) : null,
    );
  } catch {
    return null;
  }
}

// A non-secret marker survives navigation, but not a context change or reload.
let marker: string | null = null;
let markerScope: string | null = null;

function resetMarker() {
  markerScope = currentOperationScope();
  try {
    marker = markerScope
      ? Array.from(crypto.getRandomValues(new Uint32Array(4)), (value) =>
          value.toString(16).padStart(8, "0"),
        ).join("")
      : null;
  } catch {
    marker = null;
  }
}
export function currentContextMarker() {
  if (currentOperationScope() !== markerScope) resetMarker();

  return marker;
}
resetMarker();
window.addEventListener(SESSION_UPDATED_EVENT, resetMarker);
window.addEventListener("panelAddressUpdated", resetMarker);
window.addEventListener("storage", (event) => {
  if (
    event.key === null ||
    ["token", "role_id", "name", "admin"].includes(event.key)
  )
    resetMarker();
});

/** Invalidate the entire node experience, including monitor details, on switch. */
export function NodeContextBoundary({
  children,
}: {
  children: (current: () => boolean, scope: string) => ReactNode;
}) {
  const { t, isEn } = useI18n();
  const boundary = useRef(createScopeBoundary(currentOperationScope)).current;
  const [context, setContext] = useState(() => boundary.snapshot());
  const contextMarker = currentContextMarker();
  const current = useMemo(
    () => () =>
      contextMarker !== null &&
      currentContextMarker() === contextMarker &&
      boundary.isCurrent(context),
    [boundary, context, contextMarker],
  );

  useEffect(() => {
    const refresh = () => {
      boundary.invalidate();
      setContext(boundary.refresh());
    };
    const sessionChanged = () => {
      refresh();
    };
    const storageChanged = (event: StorageEvent) => {
      if (
        event.key === null ||
        ["token", "role_id", "name", "admin"].includes(event.key)
      ) {
        sessionChanged();
      }
    };

    window.addEventListener(SESSION_UPDATED_EVENT, sessionChanged);
    window.addEventListener("storage", storageChanged);
    window.addEventListener("panelAddressUpdated", refresh);
    setContext(boundary.refresh());

    return () => {
      boundary.invalidate();
      window.removeEventListener(SESSION_UPDATED_EVENT, sessionChanged);
      window.removeEventListener("storage", storageChanged);
      window.removeEventListener("panelAddressUpdated", refresh);
    };
  }, [boundary]);

  if (!context.scope)
    return (
      <p role="alert">
        {t("无法确定当前面板或登录账户，请检查面板地址并重新登录。")}
      </p>
    );

  if (!contextMarker)
    return (
      <p role="alert">
        {isEn
          ? "Secure randomness is unavailable, so this page cannot be loaded safely. Use a browser that supports secure randomness and reload."
          : "无法获取安全随机数，无法安全加载此页面。请使用支持安全随机数的浏览器并重新加载。"}
      </p>
    );

  return (
    <Fragment key={context.generation}>
      {children(current, context.scope)}
    </Fragment>
  );
}
