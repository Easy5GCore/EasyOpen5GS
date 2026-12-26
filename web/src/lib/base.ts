// Where this UI is served from. EasyManager's console shows each product's
// pages through its reverse proxy under a prefix (X-Forwarded-Prefix, for
// example /p/core-a) and with the product's own chrome hidden (embed). The
// server injects window.__EASY__ = {base, embed} into index.html; standalone
// it is {base: "", embed: false}. Every absolute URL the UI makes (API,
// websocket, downloads, images, redirects) goes through withBase.

export type EasyConfig = { base: string; embed: boolean };

function read(): EasyConfig {
  const c = (typeof window !== "undefined" ? (window as unknown as { __EASY__?: Partial<EasyConfig> }).__EASY__ : undefined) ?? {};
  const base = typeof c.base === "string" && /^\/[A-Za-z0-9/_-]{1,64}$/.test(c.base) ? c.base.replace(/\/+$/, "") : "";
  return { base, embed: c.embed === true };
}

const cfg = read();

/** BASE is the path prefix the UI is served under ("" when standalone). */
export const BASE = cfg.base;
/** EMBED: EasyManager's console frames this page: no sidebar, no top bar, no sign-in page. */
export const EMBED = cfg.embed;

/** withBase prefixes an absolute path of this app ("/api/v1/x") with the base. */
export function withBase(path: string): string {
  return BASE + path;
}
