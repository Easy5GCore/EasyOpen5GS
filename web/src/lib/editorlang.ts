// The structure of the files the Advanced editor edits, for its breadcrumb,
// outline, completion context and "Insert option": YAML paths (Open5GS,
// MongoDB), the statement trees of BIND's named.conf and freeDiameter's
// .conf files, and chrony's directive lines. Pure functions without Monaco
// (components/monaco maps them onto its providers); lines and columns are
// 0-based, offsets index the text.

/* ---------- YAML ---------- */

export type YamlToken = {
  col: number;
  kind: "dash" | "key";
  key?: string;
  /** The key has a value on its own line (a scalar, a flow collection). */
  inline?: boolean;
  /** The value is a block scalar (| or >): deeper lines are text. */
  block?: boolean;
};

// A mapping key followed by ":" and a space or the end of the line. The
// non-greedy plain key stops at the first such colon, so values may hold
// colons (2001:db8::1, http://…).
const KEY_RE =
  /^("(?:[^"\\]|\\.)*"|'(?:[^']|'')*'|[^\s#"'{}[\],&*!|>%@`][^#]*?)[ \t]*:(?=[ \t]|$)/;

function indentOf(line: string): number {
  let i = 0;
  while (i < line.length && (line[i] === " " || line[i] === "\t")) i++;
  return i;
}

function unquote(k: string): string {
  if (k.length >= 2 && k[0] === '"' && k.endsWith('"')) return k.slice(1, -1).replace(/\\(.)/g, "$1");
  if (k.length >= 2 && k[0] === "'" && k.endsWith("'")) return k.slice(1, -1).replace(/''/g, "'");
  return k;
}

/** The sequence dashes and the mapping key that start a YAML line. */
export function yamlLineTokens(line: string): YamlToken[] {
  const toks: YamlToken[] = [];
  let i = indentOf(line);
  if (i >= line.length || line[i] === "#") return toks;
  if (i === 0 && /^(---|\.\.\.)(\s|$)/.test(line)) return toks;
  while (line[i] === "-" && (i + 1 === line.length || line[i + 1] === " " || line[i + 1] === "\t")) {
    toks.push({ col: i, kind: "dash" });
    i++;
    while (line[i] === " " || line[i] === "\t") i++;
    if (i >= line.length || line[i] === "#") return toks;
  }
  const rest = line.slice(i);
  const m = KEY_RE.exec(rest);
  if (m) {
    const after = rest.slice(m[0].length).trim();
    const value = after.startsWith("#") ? "" : after;
    // An anchor or a tag alone still opens a block (defaults: &defaults).
    const opens = value === "" || /^([&!]\S*\s*)+(#.*)?$/.test(value);
    toks.push({
      col: i,
      kind: "key",
      key: unquote(m[1].trim()),
      inline: !opens,
      block: /^[|>][-+0-9]*\s*(#.*)?$/.test(value),
    });
  }
  return toks;
}

type Frame = {
  col: number;
  kind: "root" | "dash" | "key";
  key?: string;
  index?: number;
  open: boolean;
  items: number;
  line: number;
};

/** One step of a YAML path: a mapping key, or the index of a sequence item. */
export type YamlSeg = { key?: string; index?: number; line: number; col: number };

function popTo(stack: Frame[], col: number, dash: boolean) {
  while (stack.length > 1) {
    const top = stack[stack.length - 1];
    if (top.col < col) break;
    // "key:" followed by "- item" at the key's own column (compact sequence).
    if (top.col === col && dash && top.kind === "key" && top.open) break;
    stack.pop();
  }
}

function pushTokens(stack: Frame[], toks: YamlToken[], line: number) {
  popTo(stack, toks[0].col, toks[0].kind === "dash");
  for (const t of toks) {
    const parent = stack[stack.length - 1];
    if (t.kind === "dash") stack.push({ col: t.col, kind: "dash", index: parent.items++, open: true, items: 0, line });
    else stack.push({ col: t.col, kind: "key", key: t.key, open: !t.inline, items: 0, line });
  }
}

type Walk = { stack: Frame[]; skip: number };

// Runs through lines [0, upto), keeping the stack of open keys and items.
// onToken sees every key and dash with the path that leads to it.
function walk(
  lines: string[],
  upto: number,
  onToken?: (line: number, stack: Frame[], depth: number) => void,
): Walk {
  const stack: Frame[] = [{ col: -1, kind: "root", open: true, items: 0, line: -1 }];
  let skip = -1;
  for (let i = 0; i < upto && i < lines.length; i++) {
    const text = lines[i];
    if (skip >= 0) {
      if (text.trim() === "" || indentOf(text) > skip) continue;
      skip = -1;
    }
    if (/^(---|\.\.\.)(\s|$)/.test(text)) {
      stack.length = 1;
      stack[0].items = 0;
      continue;
    }
    const toks = yamlLineTokens(text);
    if (!toks.length) continue;
    pushTokens(stack, toks, i);
    if (onToken) for (let d = stack.length - toks.length; d < stack.length; d++) onToken(i, stack, d);
    const last = toks[toks.length - 1];
    if (last.block) skip = last.col;
  }
  return { stack, skip };
}

function segsOf(stack: Frame[], upto = stack.length): YamlSeg[] {
  return stack.slice(1, upto).map((f) => (f.kind === "dash" ? { index: f.index, line: f.line, col: f.col } : { key: f.key, line: f.line, col: f.col }));
}

/**
 * The path to a position: the keys and items of the line (up to the cursor
 * column) and of its parents. A blank line gives the parents of a value
 * typed at the cursor column.
 */
export function yamlPathAt(lines: string[], line: number, col?: number): YamlSeg[] {
  const { stack, skip } = walk(lines, line);
  const text = lines[line] ?? "";
  if (skip >= 0 && (text.trim() === "" || indentOf(text) > skip)) return segsOf(stack);
  const toks = yamlLineTokens(text);
  const use = toks.filter((t, i) => i === 0 || col === undefined || t.col <= col);
  if (use.length) pushTokens(stack, use, line);
  else popTo(stack, col ?? indentOf(text), false);
  return segsOf(stack);
}

/** Breadcrumb labels: "server[0]" joins a key and its item. */
export function formatYamlPath(segs: YamlSeg[]): { label: string; line: number }[] {
  const out: { label: string; line: number }[] = [];
  segs.forEach((s, i) => {
    if (s.key !== undefined) out.push({ label: s.key, line: s.line });
    else if (i > 0 && segs[i - 1].key !== undefined && out.length) {
      out[out.length - 1] = { label: `${out[out.length - 1].label}[${s.index}]`, line: s.line };
    } else out.push({ label: `[${s.index}]`, line: s.line });
  });
  return out;
}

/** A step of a catalog path ("amf.ngap.server[].address"). */
export type PathTok = { key: string; item?: undefined } | { item: true; key?: undefined };

export function parseCatalogPath(path: string): PathTok[] {
  const out: PathTok[] = [];
  for (const part of path.replace(/^yaml:/, "").split(".")) {
    if (!part) continue;
    const m = /^(.*?)((?:\[\])*)$/.exec(part)!;
    if (m[1]) out.push({ key: m[1] });
    for (let i = 0; i < m[2].length / 2; i++) out.push({ item: true });
  }
  return out;
}

export function segsToPath(segs: YamlSeg[]): PathTok[] {
  return segs.map((s) => (s.key !== undefined ? { key: s.key } : { item: true as const }));
}

/** The catalog form of a path: "amf.ngap.server[].address". */
export function catalogPathOf(toks: PathTok[]): string {
  let s = "";
  for (const t of toks) {
    if (t.item) s += "[]";
    else s += (s ? "." : "") + t.key;
  }
  return s;
}

function samePath(a: PathTok, b: PathTok): boolean {
  return a.item ? !!b.item : a.key === b.key;
}

export function isPathPrefix(prefix: PathTok[], path: PathTok[]): boolean {
  return prefix.length <= path.length && prefix.every((t, i) => samePath(t, path[i]));
}

/** The indentation step of a YAML file (2 unless it uses another). */
export function yamlIndentUnit(lines: string[]): number {
  let unit = 0;
  let prev = 0;
  for (const l of lines) {
    if (!l.trim() || l.trimStart().startsWith("#")) continue;
    const ind = indentOf(l);
    if (ind > prev && (!unit || ind - prev < unit)) unit = ind - prev;
    prev = ind;
  }
  return unit || 2;
}

function nextContent(lines: string[], from: number): { line: number; col: number; tok?: YamlToken } | undefined {
  for (let i = from; i < lines.length; i++) {
    const t = lines[i];
    if (!t.trim() || t.trimStart().startsWith("#")) continue;
    const toks = yamlLineTokens(t);
    return { line: i, col: toks[0]?.col ?? indentOf(t), tok: toks[0] };
  }
  return undefined;
}

/** Where a key typed at the cursor goes: the line and the parents there. */
export type YamlSlot = {
  /** The 0-based line the text goes on: replaces it when replace, else is inserted before it. */
  line: number;
  replace: boolean;
  indent: number;
  ctx: PathTok[];
};

export function yamlInsertSlot(lines: string[], line: number, col: number, unit = yamlIndentUnit(lines)): YamlSlot {
  const text = lines[line] ?? "";
  if (text.trim() === "") {
    const indent = Math.min(col, text.length);
    const { stack } = walk(lines, line);
    popTo(stack, indent, false);
    return { line, replace: true, indent, ctx: segsToPath(segsOf(stack)) };
  }
  const toks = yamlLineTokens(text);
  let indent = indentOf(text);
  const last = toks[toks.length - 1];
  if (last?.kind === "key" && !last.inline) {
    const next = nextContent(lines, line + 1);
    indent = next && next.col > last.col ? next.col : last.col + unit;
  } else if (last) indent = last.col;
  const { stack } = walk(lines, line + 1);
  popTo(stack, indent, false);
  return { line: line + 1, replace: false, indent, ctx: segsToPath(segsOf(stack)) };
}

/** Every key and sequence item of a file, with its full path. */
export type YamlNode = { line: number; col: number; kind: "dash" | "key"; path: PathTok[] };

export function yamlNodes(lines: string[]): YamlNode[] {
  const out: YamlNode[] = [];
  walk(lines, lines.length, (line, stack, depth) => {
    const f = stack[depth];
    out.push({ line, col: f.col, kind: f.kind === "dash" ? "dash" : "key", path: segsToPath(segsOf(stack, depth + 1)) });
  });
  return out;
}

export type YamlInsertPlan =
  | { kind: "insert"; line: number; replace: boolean; indent: number; toks: PathTok[] }
  | { kind: "existing"; line: number; col: number };

/**
 * Plans inserting a catalog key: at the cursor when the cursor sits inside
 * the key's parents and the file has no deeper part of the path (only the
 * missing levels are written); otherwise under the deepest parent the file
 * already has, at the end of its block (so an existing "server:" is reused,
 * not repeated); at the end of the file when it has none. A key the file
 * already has is returned as existing.
 */
export function planYamlInsert(lines: string[], line: number, col: number, path: PathTok[]): YamlInsertPlan {
  const unit = yamlIndentUnit(lines);
  const nodes = yamlNodes(lines);
  const exact = nodes.find((n) => n.kind === "key" && n.path.length === path.length && isPathPrefix(n.path, path));
  if (exact) return { kind: "existing", line: exact.line, col: exact.col };
  let best: YamlNode | undefined;
  for (const n of nodes) {
    if (n.path.length < path.length && isPathPrefix(n.path, path) && (!best || n.path.length >= best.path.length)) best = n;
  }
  const slot = yamlInsertSlot(lines, line, col, unit);
  if (slot.ctx.length < path.length && isPathPrefix(slot.ctx, path) && (!best || best.path.length <= slot.ctx.length)) {
    return { kind: "insert", line: slot.line, replace: slot.replace, indent: slot.indent, toks: path.slice(slot.ctx.length) };
  }
  if (!best) {
    let end = lines.length;
    while (end > 0 && !lines[end - 1].trim()) end--;
    return { kind: "insert", line: end, replace: false, indent: 0, toks: path };
  }
  let end = best.line;
  let firstChild: { col: number } | undefined;
  for (let i = best.line + 1; i < lines.length; i++) {
    const t = lines[i];
    if (!t.trim() || t.trimStart().startsWith("#")) continue;
    const toks = yamlLineTokens(t);
    const c = toks[0]?.col ?? indentOf(t);
    const compact = best.kind === "key" && toks[0]?.kind === "dash" && c === best.col;
    if (c > best.col || compact) {
      end = i;
      firstChild ??= { col: c };
    } else break;
  }
  let indent: number;
  if (best.kind === "dash") {
    const toks = yamlLineTokens(lines[best.line]);
    const after = toks.find((t) => t.col > best!.col);
    indent = after ? after.col : best.col + 2;
  } else indent = firstChild ? firstChild.col : best.col + unit;
  return { kind: "insert", line: end + 1, replace: false, indent, toks: path.slice(best.path.length) };
}

/** The value written with the last key: on its line, or as indented lines. */
export type YamlValue = { inline?: string; block?: string[] };

/** Writes keys and items as YAML lines, each indented in full. */
export function renderYamlPath(toks: PathTok[], indent: number, value: YamlValue, unit = 2): string[] {
  const out: string[] = [];
  let ind = indent;
  let dash = false;
  toks.forEach((t, k) => {
    const last = k === toks.length - 1;
    if (t.item) {
      if (dash) {
        out.push(" ".repeat(ind) + "-");
        ind += 2;
      }
      dash = true;
      if (last) out.push(" ".repeat(ind) + "- " + (value.inline ?? ""));
      return;
    }
    const prefix = " ".repeat(ind) + (dash ? "- " : "");
    if (dash) ind += 2;
    dash = false;
    if (!last) {
      out.push(prefix + t.key + ":");
      ind += unit;
    } else if (value.inline !== undefined) out.push(prefix + t.key + ": " + value.inline);
    else {
      out.push(prefix + t.key + ":");
      for (const l of value.block ?? []) out.push(" ".repeat(ind + unit) + l);
    }
  });
  return out;
}

/* ---------- BIND (named.conf) and freeDiameter (.conf) ---------- */

export type ConfLang = "bind" | "freediameter";

export type Word = { text: string; start: number; end: number };

/** A statement: its words up to ";" and the statements of its { } blocks. */
export type Stmt = {
  words: Word[];
  start: number;
  end: number;
  children: Stmt[];
  blocks: number;
  closed: boolean;
};

export type ConfParse = {
  stmts: Stmt[];
  /** The statements whose block is still open at the end, outermost first. */
  open: Stmt[];
  /** The statement being written at the end, if any. */
  current: Stmt | null;
  inComment: boolean;
  inString: boolean;
};

function isFdPunct(c: string) {
  return c === "=" || c === "," || c === ":";
}

/**
 * Parses BIND's or freeDiameter's C-like syntax: words, quoted strings,
 * { } blocks and ";" ends; # comments (and // and block comments for BIND).
 * Text cut at the cursor parses too: open blocks and the unfinished
 * statement are reported.
 */
export function parseConf(text: string, lang: ConfLang): ConfParse {
  const root: Stmt = { words: [], start: 0, end: text.length, children: [], blocks: 1, closed: false };
  const stack: Stmt[] = [root];
  let cur: Stmt | null = null;
  let inComment = false;
  let inString = false;
  const n = text.length;
  const begin = (pos: number): Stmt => {
    if (!cur) {
      cur = { words: [], start: pos, end: pos, children: [], blocks: 0, closed: false };
      stack[stack.length - 1].children.push(cur);
    }
    return cur;
  };
  const addWord = (start: number, end: number) => {
    const s = begin(start);
    s.words.push({ text: text.slice(start, end), start, end });
    s.end = end;
  };
  let i = 0;
  while (i < n) {
    const c = text[i];
    if (c === " " || c === "\t" || c === "\n" || c === "\r") {
      i++;
      continue;
    }
    if (c === "#" || (lang === "bind" && c === "/" && text[i + 1] === "/")) {
      const e = text.indexOf("\n", i);
      if (e < 0) {
        inComment = true;
        break;
      }
      i = e;
      continue;
    }
    if (lang === "bind" && c === "/" && text[i + 1] === "*") {
      const e = text.indexOf("*/", i + 2);
      if (e < 0) {
        inComment = true;
        break;
      }
      i = e + 2;
      continue;
    }
    if (c === '"') {
      let j = i + 1;
      while (j < n && text[j] !== '"') j += text[j] === "\\" ? 2 : 1;
      if (j >= n) {
        inString = true;
        addWord(i, n);
        break;
      }
      addWord(i, j + 1);
      i = j + 1;
      continue;
    }
    if (c === "{") {
      const s = begin(i);
      s.blocks++;
      s.end = i + 1;
      stack.push(s);
      cur = null;
      i++;
      continue;
    }
    if (c === "}") {
      if (stack.length > 1) {
        const owner = stack.pop()!;
        owner.end = i + 1;
        cur = owner;
      } else cur = null;
      i++;
      continue;
    }
    if (c === ";") {
      if (cur) {
        cur.end = i + 1;
        cur.closed = true;
        cur = null;
      }
      i++;
      continue;
    }
    if (lang === "freediameter" && isFdPunct(c)) {
      addWord(i, i + 1);
      i++;
      continue;
    }
    let j = i;
    while (j < n) {
      const d = text[j];
      if (d === " " || d === "\t" || d === "\n" || d === "\r" || d === "{" || d === "}" || d === ";" || d === '"' || d === "#") break;
      if (lang === "freediameter" && isFdPunct(d)) break;
      if (lang === "bind" && d === "/" && (text[j + 1] === "/" || text[j + 1] === "*")) break;
      j++;
    }
    addWord(i, j);
    i = j;
  }
  return { stmts: root.children, open: stack.slice(1), current: cur, inComment, inString };
}

/** What is being typed at an offset, for completion and hover. */
export type CursorContext = {
  /** The first word of a statement or directive is being typed. */
  atStart: boolean;
  /** The part of the word before the cursor. */
  prefix: string;
  /** The first words of the enclosing blocks, outermost first. */
  blocks: string[];
  /** The statement's first word, when a value is being typed. */
  directive?: string;
  /** The words of the statement before the prefix. */
  words: string[];
  inComment: boolean;
  inString: boolean;
};

const CHRONY_COMMENT_START = /^\s*[#!;%]/;

export function cursorContext(lang: string, text: string, offset: number): CursorContext {
  const before = text.slice(0, offset);
  if (lang === "bind" || lang === "freediameter") {
    const r = parseConf(before, lang);
    const blocks = r.open.map((s) => s.words[0]?.text ?? "");
    let words = r.current?.words ?? [];
    let prefix = "";
    const last = words[words.length - 1];
    if (last && last.end === offset && !(lang === "freediameter" && isFdPunct(last.text))) {
      prefix = r.inString ? last.text.slice(1) : last.text;
      words = words.slice(0, -1);
    }
    return {
      atStart: words.length === 0 && !r.inComment && !r.inString,
      prefix,
      blocks,
      directive: words[0]?.text,
      words: words.map((w) => w.text),
      inComment: r.inComment,
      inString: r.inString,
    };
  }
  // chrony and other line-based files: "directive args…".
  const lb = before.slice(before.lastIndexOf("\n") + 1);
  const inComment = CHRONY_COMMENT_START.test(lb) || /\s#/.test(lb);
  const m = /^\s*(\S*)$/.exec(lb);
  if (m) return { atStart: !inComment, prefix: m[1], blocks: [], words: [], inComment, inString: false };
  const words = lb.trim().split(/\s+/);
  const prefix = /\s$/.test(lb) ? "" : words.pop()!;
  return { atStart: false, prefix, blocks: [], directive: words[0], words, inComment, inString: false };
}

/** An outline entry; offsets into the text. */
export type OutlineItem = {
  name: string;
  detail: string;
  kind: "block" | "statement" | "flag";
  start: number;
  end: number;
  nameStart: number;
  nameEnd: number;
  children: OutlineItem[];
};

function short(s: string, max = 60) {
  return s.length > max ? s.slice(0, max - 1) + "…" : s;
}

function stmtDetail(s: Stmt, lang: ConfLang): string {
  let ws = s.words.slice(1).map((w) => w.text);
  if (lang === "freediameter" && ws[0] === "=") ws = ws.slice(1);
  return short(ws.join(" ").replace(/\s+,/g, ","));
}

// An address list ({ any; 10.0.0.0/8; }) is not worth an outline level.
function listsStatements(s: Stmt): boolean {
  return s.children.some((c) => c.words.length > 1 || c.blocks > 0);
}

function stmtItems(stmts: Stmt[], lang: ConfLang): OutlineItem[] {
  return stmts
    .filter((s) => s.words.length > 0)
    .map((s) => {
      const name = s.words[0];
      const flag = lang === "freediameter" && s.words.length === 1 && !s.blocks;
      return {
        name: name.text,
        detail: stmtDetail(s, lang),
        kind: s.blocks ? "block" : flag ? "flag" : "statement",
        start: s.start,
        end: Math.max(s.end, name.end),
        nameStart: name.start,
        nameEnd: name.end,
        children: s.blocks && (lang === "freediameter" || listsStatements(s)) ? stmtItems(s.children, lang) : [],
      };
    });
}

export function confOutline(text: string, lang: ConfLang): OutlineItem[] {
  return stmtItems(parseConf(text, lang).stmts, lang);
}

/** chrony: one directive per line. */
export type ChronyLine = { name: string; args: string[]; line: number; start: number; end: number; nameEnd: number };

export function chronyLines(text: string): ChronyLine[] {
  const out: ChronyLine[] = [];
  let off = 0;
  text.split("\n").forEach((raw, line) => {
    const start = off;
    off += raw.length + 1;
    if (!raw.trim() || CHRONY_COMMENT_START.test(raw)) return;
    const body = raw.replace(/\s#.*$/, "");
    const ind = indentOf(body);
    const words = body.trim().split(/\s+/);
    out.push({ name: words[0], args: words.slice(1), line, start: start + ind, end: start + body.trimEnd().length, nameEnd: start + ind + words[0].length });
  });
  return out;
}

export function chronyOutline(text: string): OutlineItem[] {
  return chronyLines(text).map((d) => ({
    name: d.name,
    detail: short(d.args.join(" ")),
    kind: d.args.length ? "statement" : "flag",
    start: d.start,
    end: d.end,
    nameStart: d.start,
    nameEnd: d.nameEnd,
    children: [],
  }));
}

/** Breadcrumb of a BIND, freeDiameter or chrony file at an offset. */
export function confPathAt(lang: string, text: string, offset: number): { label: string; offset: number }[] {
  if (lang === "chrony") {
    let line = 0;
    for (let i = 0; i < offset && i < text.length; i++) if (text[i] === "\n") line++;
    const d = chronyLines(text).find((l) => l.line === line);
    return d ? [{ label: crumb(d.name, d.args[0]), offset: d.start }] : [];
  }
  if (lang !== "bind" && lang !== "freediameter") return [];
  const out: { label: string; offset: number }[] = [];
  let level = parseConf(text, lang).stmts;
  for (;;) {
    const s = level.find((x) => x.words.length && x.start <= offset && offset <= Math.max(x.end, x.words[x.words.length - 1].end));
    if (!s) break;
    const args = s.words.slice(1).filter((w) => !isFdPunct(w.text));
    out.push({ label: crumb(s.words[0].text, s.blocks ? args[0]?.text : undefined), offset: s.start });
    if (!s.blocks) break;
    level = s.children;
  }
  return out;
}

function crumb(name: string, arg?: string) {
  return arg ? `${name} ${short(arg, 40)}` : name;
}

/* ---------- small text helpers ---------- */

/** Offsets of each line start, for offset ↔ line/column. */
export function lineStarts(text: string): number[] {
  const out = [0];
  for (let i = 0; i < text.length; i++) if (text[i] === "\n") out.push(i + 1);
  return out;
}

export function positionAt(starts: number[], offset: number): { line: number; col: number } {
  let lo = 0;
  let hi = starts.length - 1;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (starts[mid] <= offset) lo = mid;
    else hi = mid - 1;
  }
  return { line: lo, col: offset - starts[lo] };
}
