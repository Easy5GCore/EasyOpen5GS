// The host's time zone is the one phones show: the MME (4G) and AMF (5G)
// send the host's local zone to every phone that attaches or registers.

const UTC_NAMES = new Set([
  "", "utc", "etc/utc", "etc/uct", "uct", "etc/universal", "universal", "etc/zulu", "zulu",
  "etc/gmt", "gmt", "etc/gmt+0", "etc/gmt-0", "etc/gmt0", "etc/greenwich",
]);

/** isUtcZone: the zone name is plain UTC (empty counts: the host reports UTC). */
export function isUtcZone(zone: string | undefined | null): boolean {
  return UTC_NAMES.has((zone ?? "").trim().toLowerCase());
}

/** browserZone: this browser's IANA zone, or "" when it can't tell. */
export function browserZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "";
  } catch {
    return "";
  }
}

/** prefillZone: the zone the wizard proposes: the browser's, when it is a
 * real (non-UTC) zone the host knows. "" when there is nothing useful. */
export function prefillZone(browser: string, known: readonly string[] | undefined): string {
  if (!browser || isUtcZone(browser)) return "";
  if (known && known.length > 0 && !known.includes(browser)) return "";
  return browser;
}

/** needsZoneAsk: the wizard asks for the network's time zone while the host
 * is still on UTC (the zone is known: an unknown one never prompts). */
export function needsZoneAsk(hostZone: string | undefined | null): boolean {
  return hostZone !== undefined && hostZone !== null && isUtcZone(hostZone);
}

/** utcHint: the non-blocking advice for a host on UTC while the browser is
 * not. null when there is nothing to say. */
export function utcHint(hostZone: string | undefined | null, browser: string): string | null {
  if (hostZone === undefined || hostZone === null) return null;
  if (!isUtcZone(hostZone) || !browser || isUtcZone(browser)) return null;
  return "Phones on this network will show UTC time. Set the network time zone.";
}
