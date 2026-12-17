// The appliance's 3GPP DNS names, offered by the Advanced editor wherever a
// value is typed. The PLMN comes from names the open files already carry
// (amf.5gc.mnc070.mcc999.3gppnetwork.org): the appliance's BIND serves
// <nf>.5gc.mnc<MNC>.mcc<MCC>.3gppnetwork.org for the 5GC functions and
// <nf>.epc.… for the EPC ones. Pure functions, no Monaco.

export type Plmn = { mcc: string; mnc: string };

export const NF_5GC = ["nrf", "scp", "amf", "smf", "upf", "ausf", "udm", "udr", "pcf", "nssf", "bsf"] as const;
export const NF_EPC = ["mme", "sgwc", "sgwu", "hss", "pcrf", "smf", "pgw", "upf"] as const;

export const DNS_NAME_LABEL = "EasyOpen5GS DNS name (BIND)";

const FQDN = /\b[a-z0-9-]+\.(?:5gc|epc|ims)\.mnc(\d{3})\.mcc(\d{3})\.3gppnetwork\.org\b/gi;

/** The PLMNs named in the texts, the most used first. */
export function findPlmns(texts: string[]): Plmn[] {
  const counts = new Map<string, number>();
  for (const t of texts) {
    for (const m of t.matchAll(FQDN)) {
      const k = `${m[2]}/${m[1]}`;
      counts.set(k, (counts.get(k) ?? 0) + 1);
    }
  }
  return [...counts.entries()]
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .map(([k]) => {
      const [mcc, mnc] = k.split("/");
      return { mcc, mnc };
    });
}

export type DnsName = { name: string; nf: string; domain: "5gc" | "epc"; plmn: Plmn };

export function applianceDnsNames(plmns: Plmn[]): DnsName[] {
  const out: DnsName[] = [];
  for (const plmn of plmns) {
    const suffix = `mnc${plmn.mnc}.mcc${plmn.mcc}.3gppnetwork.org`;
    for (const nf of NF_5GC) out.push({ name: `${nf}.5gc.${suffix}`, nf, domain: "5gc", plmn });
    for (const nf of NF_EPC) out.push({ name: `${nf}.epc.${suffix}`, nf, domain: "epc", plmn });
  }
  return out;
}

/** The host name around the cursor: its start column and the text before the cursor. */
export function hostnameBefore(lineBefore: string): { start: number; text: string } {
  const m = /[A-Za-z0-9_.-]*$/.exec(lineBefore)!;
  return { start: m.index, text: m[0] };
}

const COMMENT: Record<string, RegExp> = {
  yaml: /(^|\s)#/,
  freediameter: /#/,
  chrony: /^\s*[#!;%]|\s#/,
  bind: /\/\/|#|\/\*/,
  dns: /;/,
  ini: /^\s*[#;]/,
  hosts: /#/,
  nftables: /#/,
  frr: /^\s*!/,
  shell: /(^|\s)#/,
  python: /(^|\s)#/,
};

/**
 * Whether a value (rather than a key, a directive or a comment) is being
 * typed, from the line text before the cursor.
 */
export function isValuePosition(lang: string, lineBefore: string): boolean {
  // The text before the word being typed: a comment marker there means a comment.
  const head = lineBefore.slice(0, hostnameBefore(lineBefore).start);
  if (COMMENT[lang]?.test(head)) return false;
  switch (lang) {
    case "yaml":
      return /:\s+["']?$/.test(head) || /^\s*(-\s+)+["']?$/.test(head) || /[[,]\s*["']?$/.test(head) || /:\/\/$/.test(head);
    case "freediameter":
      return /=/.test(head) || /"$/.test(head);
    case "json":
      return /:\s*"$/.test(head) || /[[,]\s*"$/.test(head);
    case "xml":
      return />$/.test(head) || /="$/.test(head);
    default:
      // Any word after the first one on the line.
      return /\S/.test(head);
  }
}
