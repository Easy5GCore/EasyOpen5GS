// The easy-app protocol between a product's UI framed by EasyManager's
// console (embed mode) and the console that frames it (EasyManager
// architecture 10.3). Same origin only.
//
//   product → console: {source:"easy-app", type:"ready"|"route", path, title}
//                      {source:"easy-app", type:"auth"} (a 401: the console signs in again)
//   console → product: {source:"easymanager", type:"navigate", path}
import { EMBED } from "./base.ts";

export type AppMessage =
  | { source: "easy-app"; type: "ready" | "route"; path: string; title: string }
  | { source: "easy-app"; type: "auth" };

/** postToParent sends a message to the framing console (no-op when not embedded). */
export function postToParent(msg: AppMessage): void {
  if (!EMBED || typeof window === "undefined" || window.parent === window) return;
  window.parent.postMessage(msg, window.location.origin);
}

/** notifyAuth tells the console this page's session is missing or ended. */
export function notifyAuth(): void {
  postToParent({ source: "easy-app", type: "auth" });
}

/** navigateTarget is the path of a console "navigate" message, or "" when the message is not one,
 * comes from another origin, or names anything but a path of this app. */
export function navigateTarget(origin: string, ownOrigin: string, data: unknown): string {
  if (origin !== ownOrigin || !data || typeof data !== "object") return "";
  const m = data as { source?: unknown; type?: unknown; path?: unknown };
  if (m.source !== "easymanager" || m.type !== "navigate" || typeof m.path !== "string") return "";
  const p = m.path;
  if (!p.startsWith("/") || p.startsWith("//") || p.includes("\\") || p.length > 512) return "";
  return p;
}

type RouterLike = {
  state: { location: { pathname: string; search?: unknown; searchStr?: string } };
  subscribe: (ev: "onResolved", fn: () => void) => () => void;
  navigate: (o: { to: string }) => unknown;
};

/** startEmbedBridge reports every resolved route to the console and follows its navigate messages. */
export function startEmbedBridge(router: RouterLike): void {
  if (!EMBED || typeof window === "undefined" || window.parent === window) return;
  const report = (type: "ready" | "route") => {
    const l = router.state.location;
    postToParent({ source: "easy-app", type, path: l.pathname + (l.searchStr ?? ""), title: document.title });
  };
  let first = true;
  router.subscribe("onResolved", () => {
    report(first ? "ready" : "route");
    first = false;
  });
  window.addEventListener("message", (e) => {
    const p = navigateTarget(e.origin, window.location.origin, e.data);
    if (p) void router.navigate({ to: p });
  });
}
