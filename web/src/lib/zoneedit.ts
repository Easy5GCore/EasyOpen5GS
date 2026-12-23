// The zone editor on the DNS page's Records tab: the operator's records
// (the core plan's dns.records) as a table and as zone-file text (the
// Advanced view). Generated records are the plan's and read-only; an A
// record with Override answers one of the core's own names instead. The
// Go side (internal/core dnsrecords.go) checks every record again.

/** One operator record as the core plan holds it (core.DNSRecord). */
export type OpRecord = {
  name: string;
  type?: string;
  address?: string;
  data?: string;
  ttl?: number;
  override?: boolean;
};

export type Info = { title: string; explain: string; example: string };

/** Every record type an operator record may have, with its words. */
export const recordTypes: Record<string, Info> = {
  A: { title: "A", explain: "An IPv4 address for the name.", example: "192.0.2.60" },
  AAAA: { title: "AAAA", explain: "An IPv6 address for the name.", example: "2001:db8::60" },
  CNAME: {
    title: "CNAME",
    explain: "The name is an alias of another name (a CNAME's name holds no other record).",
    example: "portal.example.net.",
  },
  SRV: {
    title: "SRV",
    explain: "A service's server: priority, weight, port and target name (RFC 2782). The name starts with _service._proto.",
    example: "0 0 5060 sip.example.net.",
  },
  NAPTR: {
    title: "NAPTR",
    explain: 'Rewrite rules (RFC 3403): order, preference, "flags", "service", "regexp" and the replacement name, as SIP routing uses them.',
    example: '10 50 "s" "SIP+D2U" "" _sip._udp.example.net.',
  },
  TXT: { title: "TXT", explain: "Free text (quoted when it is not already).", example: '"v=spf1 -all"' },
  MX: { title: "MX", explain: "A mail server: preference and name.", example: "10 mail.example.net." },
  PTR: { title: "PTR", explain: "The name an address maps back to (in a reverse zone).", example: "host.example.net." },
};

export const typeOrder = ["A", "AAAA", "CNAME", "SRV", "NAPTR", "TXT", "MX", "PTR"];

/** A record's type, A when empty. */
export function typeOf(r: OpRecord): string {
  return (r.type || "A").toUpperCase();
}

/** Whether the type keeps its value in address (A, AAAA) rather than data. */
export function usesAddress(t: string): boolean {
  return t === "A" || t === "AAAA";
}

/** The record's value as the table and the zone file show it. */
export function valueOf(r: OpRecord): string {
  return usesAddress(typeOf(r)) ? (r.address ?? "") : (r.data ?? "");
}

/** A record with a new value in the right field. */
export function withValue(r: OpRecord, v: string): OpRecord {
  const t = typeOf(r);
  const out: OpRecord = { name: r.name };
  if (t !== "A") out.type = t;
  if (usesAddress(t)) out.address = v.trim();
  else {
    out.address = "";
    out.data = v.trim();
  }
  if (r.ttl) out.ttl = r.ttl;
  if (r.override && t === "A") out.override = true;
  return out;
}

/** One line of the Advanced view: name [ttl] [IN] type value [; override]. */
export function recordLine(r: OpRecord): string {
  const ttl = r.ttl ? ` ${r.ttl}` : "";
  const ov = r.override ? " ; override" : "";
  return `${r.name}.${ttl} IN ${typeOf(r)} ${valueOf(r)}${ov}`;
}

export const zoneHeader = [
  "; Local records of the core plan (dns.records), one per line:",
  ";   name [ttl] [IN] type value",
  "; Names are absolute. An A record ending in ; override answers one of the",
  "; core's own names with this address. Generated records are not listed:",
  "; they follow the core plan.",
];

/** The operator records as zone-file text. */
export function toZoneText(rs: OpRecord[]): string {
  return [...zoneHeader, ...rs.map(recordLine)].join("\n") + "\n";
}

export type ParseError = { line: number; message: string };

/** Parses the Advanced view back into records; errors name their line. */
export function parseZoneText(text: string): { records: OpRecord[]; errors: ParseError[] } {
  const records: OpRecord[] = [];
  const errors: ParseError[] = [];
  text.split("\n").forEach((raw, i) => {
    const line = i + 1;
    let body = raw;
    let override = false;
    // A comment starts at a ; outside quotes.
    let q = false;
    for (let k = 0; k < raw.length; k++) {
      if (raw[k] === '"') q = !q;
      if (raw[k] === ";" && !q) {
        body = raw.slice(0, k);
        override = /^\s*override\s*$/i.test(raw.slice(k + 1));
        break;
      }
    }
    const f = body.trim().split(/\s+/).filter(Boolean);
    if (f.length === 0) return;
    const name = f.shift()!.toLowerCase().replace(/\.$/, "");
    let ttl = 0;
    if (f.length && /^\d+$/.test(f[0])) ttl = Number(f.shift());
    if (f.length && f[0].toUpperCase() === "IN") f.shift();
    const type = (f.shift() ?? "").toUpperCase();
    if (!typeOrder.includes(type)) {
      errors.push({ line, message: `Type "${type || "(none)"}": one of ${typeOrder.join(", ")}` });
      return;
    }
    const value = f.join(" ");
    if (!name || !value) {
      errors.push({ line, message: "Give a name, a type and a value" });
      return;
    }
    if (override && type !== "A") {
      errors.push({ line, message: "Only an A record overrides" });
      return;
    }
    const r = withValue({ name, type, ttl: ttl || undefined, override }, value);
    records.push(r);
  });
  return { records, errors };
}

/** The draft problems of one record (field dns.records[i], any part). */
export function recordProblems<P extends { field: string; message: string; severity: string }>(problems: P[], i: number): P[] {
  const f = `dns.records[${i}]`;
  return problems.filter((p) => p.field === f || p.field.startsWith(f + "."));
}

/** Whether two record lists are the same (ignoring empty optional fields). */
export function sameRecords(a: OpRecord[], b: OpRecord[]): boolean {
  const norm = (rs: OpRecord[]) => JSON.stringify(rs.map((r) => withValue(r, valueOf(r))));
  return norm(a) === norm(b);
}
