// Recorded demonstration data is deliberately excluded from this source distribution.
// Refuse demo builds rather than fabricate data or silently target a live backend.
if (import.meta.env.VITE_DEMO === "true") {
  throw new Error("Demo mode is unavailable in this source distribution");
}

export const IS_DEMO = false;
export type DemoRole = "admin" | "user";
const unavailable = (): never => {
  throw new Error("Demo mode is unavailable in this source distribution");
};
export const getDemoRole = (): DemoRole => unavailable();
export const switchDemoRole = (_role: DemoRole): void => unavailable();
export const installDemo = (): void => unavailable();
export const demoLatestVersion = async (): Promise<string | null> => unavailable();
export const startDemoRealtime = (
  _onMessage: (m: Record<string, unknown>) => void,
): (() => void) => unavailable();
