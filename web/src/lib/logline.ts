// Structured log lines for the log viewer: JSON (Go's slog in the EasyOpen5GS
// API and agent, and similar loggers) and logfmt (Grafana, Prometheus) split
// into the line's own level, its message and the remaining fields.
// The agent has already masked secrets in the text; this only re-lays it out.

export type LogField = { key: string; value: string };

export type ParsedLog = {
  format: "json" | "logfmt";
  /** The human message ("msg" or "message"); empty when the line has none. */
  message: string;
  /** The other fields in line order; the timestamp is dropped (the row shows it). */
  fields: LogField[];
  /** Syslog priority (0 emergency … 7 debug) from the line's level, when it names one. */
  priority?: number;
};

const MSG_KEYS = new Set(["msg", "message"]);
const LEVEL_KEYS = new Set(["level", "lvl", "severity"]);
const TIME_KEYS = new Set(["time", "ts", "t", "timestamp", "@timestamp"]);

// Level words: Go slog, Grafana ("dbug", "eror", "crit"), zap ("panic",
// "dpanic") and the syslog names. Same table as the agent's priority filter.
const LEVELS: Record<string, number> = {
  emerg: 0,
  emergency: 0,
  alert: 1,
  crit: 2,
  critical: 2,
  fatal: 2,
  panic: 2,
  dpanic: 2,
  err: 3,
  eror: 3,
  error: 3,
  warn: 4,
  warning: 4,
  notice: 5,
  info: 6,
  debug: 7,
  dbug: 7,
  trace: 7,
};

/** levelPriority maps a level word ("WARN", "info", "DEBUG-4") to a syslog priority. */
export function levelPriority(level: string): number | undefined {
  // slog names the levels between the standard ones "INFO+2", "DEBUG-4".
  const word = level.trim().toLowerCase().replace(/[+-]\d+$/, "");
  return Object.hasOwn(LEVELS, word) ? LEVELS[word] : undefined;
}

const looksLikeTime = (v: unknown) =>
  typeof v === "number" ||
  (typeof v === "string" && /^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}/.test(v));

function valueText(v: unknown): string {
  if (typeof v === "string") return v;
  if (v === null || v === undefined) return "null";
  if (typeof v === "object") return JSON.stringify(v);
  return String(v);
}

/** flatten adds an object's fields with dotted keys (slog groups); deep values stay JSON. */
function flatten(
  obj: Record<string, unknown>,
  prefix: string,
  out: LogField[],
  depth: number,
) {
  for (const [k, v] of Object.entries(obj)) {
    const key = prefix + k;
    if (v && typeof v === "object" && !Array.isArray(v) && depth < 3) {
      const inner = v as Record<string, unknown>;
      if (Object.keys(inner).length > 0) {
        flatten(inner, key + ".", out, depth + 1);
        continue;
      }
    }
    out.push({ key, value: valueText(v) });
  }
}

/** build splits the top-level pairs; null when they don't look like a log record. */
function build(
  format: ParsedLog["format"],
  pairs: [string, unknown][],
): ParsedLog | null {
  let message: string | undefined;
  let priority: number | undefined;
  let hasLevel = false;
  const fields: LogField[] = [];
  for (const [k, v] of pairs) {
    const lk = k.toLowerCase();
    if (message === undefined && MSG_KEYS.has(lk)) {
      message = valueText(v);
      continue;
    }
    if (!hasLevel && LEVEL_KEYS.has(lk) && typeof v === "string") {
      const p = levelPriority(v);
      if (p !== undefined) {
        hasLevel = true;
        priority = p;
        continue;
      }
    }
    if (TIME_KEYS.has(lk) && looksLikeTime(v)) continue;
    if (v && typeof v === "object" && !Array.isArray(v))
      flatten({ [k]: v }, "", fields, 0);
    else fields.push({ key: k, value: valueText(v) });
  }
  if (message === undefined && !hasLevel) return null;
  return { format, message: message ?? "", fields, priority };
}

function parseJSONLine(s: string): ParsedLog | null {
  let v: unknown;
  try {
    v = JSON.parse(s);
  } catch {
    return null;
  }
  if (!v || typeof v !== "object" || Array.isArray(v)) return null;
  return build("json", Object.entries(v as Record<string, unknown>));
}

const LOGFMT_START = /^[A-Za-z_][\w.\-/]*=/;
const isBlank = (c: string) => c === " " || c === "\t";

/** parseLogfmt reads key=value / key="quoted value" pairs; null on anything else. */
function parseLogfmt(s: string): ParsedLog | null {
  if (!LOGFMT_START.test(s)) return null;
  const pairs: [string, string][] = [];
  const n = s.length;
  let i = 0;
  while (i < n) {
    while (i < n && isBlank(s[i])) i++;
    if (i >= n) break;
    const ks = i;
    while (i < n && s[i] !== "=" && !isBlank(s[i]) && s[i] !== '"') i++;
    // A bare word or a quote in a key: free text, not logfmt.
    if (i === ks || s[i] !== "=") return null;
    const key = s.slice(ks, i);
    i++; // "="
    let value = "";
    if (s[i] === '"') {
      i++;
      let closed = false;
      while (i < n) {
        const c = s[i];
        if (c === '"') {
          closed = true;
          i++;
          break;
        }
        if (c === "\\" && i + 1 < n) {
          const e = s[i + 1];
          if (e === "u" && /^[0-9a-fA-F]{4}$/.test(s.slice(i + 2, i + 6))) {
            value += String.fromCharCode(parseInt(s.slice(i + 2, i + 6), 16));
            i += 6;
            continue;
          }
          value += e === "n" ? "\n" : e === "t" ? "\t" : e === "r" ? "\r" : e;
          i += 2;
          continue;
        }
        value += c;
        i++;
      }
      if (!closed || (i < n && !isBlank(s[i]))) return null;
    } else {
      const vs = i;
      while (i < n && !isBlank(s[i])) i++;
      value = s.slice(vs, i);
    }
    pairs.push([key, value]);
  }
  if (pairs.length < 2) return null;
  return build("logfmt", pairs);
}

/**
 * parseLogLine splits a JSON or logfmt log message into level, message and
 * fields; null for any other text (shown as it is).
 */
export function parseLogLine(message: string): ParsedLog | null {
  const s = message.trim();
  if (s.length < 2) return null;
  if (s.startsWith("{") && s.endsWith("}")) return parseJSONLine(s);
  return parseLogfmt(s);
}

/** fieldValueText shows a field value as in logfmt: quoted when it has blanks or is empty. */
export function fieldValueText(v: string): string {
  return v === "" || /[\s"]/.test(v) ? JSON.stringify(v) : v;
}
