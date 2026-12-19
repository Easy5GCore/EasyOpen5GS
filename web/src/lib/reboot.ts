// Pure helpers for the host reboot: the confirmation gate, the counts the
// dialog shows and the state machine behind the "Rebooting the host" overlay.
// Pure, so they are tested without a browser.

/** The word the operator types to enable "Reboot now". */
export const REBOOT_WORD = "reboot";
/** How often the overlay polls /healthz. */
export const POLL_INTERVAL_MS = 3_000;
/** After this long without the host going down the overlay says so (and keeps polling). */
export const NOT_DOWN_AFTER_MS = 60_000;
/** After this long the overlay gives up. */
export const GIVE_UP_AFTER_MS = 10 * 60_000;

/** rebootConfirmed is true when the typed text is the confirmation word. */
export function rebootConfirmed(typed: string): boolean {
  return typed.trim().toLowerCase() === REBOOT_WORD;
}

/** The core's live figures the dialog lists (-1 or undefined = unknown). */
export interface RebootImpactInput {
  ues_4g?: number;
  ues_5g?: number;
  registered_5g?: number;
  sessions?: number;
  enbs?: number;
  gnbs?: number;
}

export interface RebootImpact {
  ues: number;
  sessions: number;
  radios: number;
}

const known = (n: number | undefined | null): n is number => typeof n === "number" && n >= 0;

function sum(...xs: (number | undefined | null)[]): number {
  const k = xs.filter(known);
  return k.length === 0 ? -1 : k.reduce((a, b) => a + b, 0);
}

/**
 * rebootImpact is what a reboot drops: connected UEs (4G at the MME plus 5G
 * registered at the AMF, as the Overview counts them), active sessions, and
 * connected eNBs plus gNBs. -1 is unknown.
 */
export function rebootImpact(r: RebootImpactInput | undefined): RebootImpact {
  if (!r) return { ues: -1, sessions: -1, radios: -1 };
  return {
    ues: sum(r.ues_4g, known(r.registered_5g) ? r.registered_5g : r.ues_5g),
    sessions: known(r.sessions) ? r.sessions : -1,
    radios: sum(r.enbs, r.gnbs),
  };
}

/** count formats a figure, "unknown" for -1. */
export function countText(n: number): string {
  return n >= 0 ? String(n) : "unknown";
}

export type RebootPhase = "waiting_down" | "waiting_up" | "back" | "gave_up";

export interface RebootWatch {
  phase: RebootPhase;
  /** The host has not gone down within NOT_DOWN_AFTER_MS of the request. */
  notDownYet: boolean;
}

export const startWatch: RebootWatch = { phase: "waiting_down", notDownYet: false };

/**
 * nextWatch advances the overlay by one poll: ok is whether /healthz answered,
 * elapsedMs the time since the reboot was accepted. It first waits for a
 * failure (the host went down), then for a success (it is back).
 */
export function nextWatch(w: RebootWatch, ok: boolean, elapsedMs: number): RebootWatch {
  if (w.phase === "back" || w.phase === "gave_up") return w;
  if (w.phase === "waiting_down") {
    if (!ok) return { phase: "waiting_up", notDownYet: false };
    if (elapsedMs >= GIVE_UP_AFTER_MS) return { phase: "gave_up", notDownYet: true };
    return { phase: "waiting_down", notDownYet: elapsedMs >= NOT_DOWN_AFTER_MS };
  }
  if (ok) return { phase: "back", notDownYet: false };
  if (elapsedMs >= GIVE_UP_AFTER_MS) return { phase: "gave_up", notDownYet: false };
  return w;
}

/** watchMessage is the overlay's status line. */
export function watchMessage(w: RebootWatch): string {
  switch (w.phase) {
    case "back":
      return "The host is back";
    case "gave_up":
      return "The host did not come back within 10 minutes. Check the console or your hypervisor.";
    case "waiting_up":
      return "The host is down. Waiting for it to come back…";
    default:
      return w.notDownYet ? "The host has not gone down yet" : "Waiting for the host to go down…";
  }
}
