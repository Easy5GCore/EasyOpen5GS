// Completion, hover, outline and checks for freeDiameter, chrony and BIND
// files from the settings catalog, the appliance's DNS names for every
// language, and the editor's breadcrumb and "Insert option". Providers are
// registered once per language; each looks up the catalog bound to the
// model it is asked about (bindCatalog), so several editors never stack
// providers. The parsing lives in lib/editorlang, lib/editorcatalog and
// lib/editordns (pure and unit-tested).
import * as monaco from "monaco-editor";
import type { CatalogEntry } from "@/lib/api";
import {
  catalogPathOf,
  chronyOutline,
  confOutline,
  confPathAt,
  cursorContext,
  formatYamlPath,
  isPathPrefix,
  parseConf,
  planYamlInsert,
  renderYamlPath,
  yamlIndentUnit,
  yamlInsertSlot,
  yamlPathAt,
  type OutlineItem,
} from "@/lib/editorlang";
import {
  CHRONY_OPTIONS,
  directiveOf,
  directiveSnippet,
  FD_PEER_PARAMS,
  findDirective,
  hoverMarkdown,
  lintConf,
  snippetText,
  statementEntries,
  usableEntries,
  valueChoices,
  yamlValue,
  type Entry,
} from "@/lib/editorcatalog";
import { applianceDnsNames, DNS_NAME_LABEL, findPlmns, hostnameBefore, isValuePosition } from "@/lib/editordns";

/** The settings catalog of the file an editor shows. */
export type EditorCatalog = { project: string; component: string; title?: string; entries: CatalogEntry[] };

const catalogs = new Map<string, EditorCatalog>();
const CATALOG_LANGS = ["freediameter", "chrony", "bind"];
const LINT_OWNER = "easyopen5gs";
const { CompletionItemKind: Kind, CompletionItemInsertTextRule: Rule, SymbolKind } = monaco.languages;

function catalogOf(model: monaco.editor.ITextModel): EditorCatalog | undefined {
  return catalogs.get(model.uri.toString());
}

function entriesOf(model: monaco.editor.ITextModel): Entry[] {
  return catalogOf(model)?.entries ?? [];
}

function rangeOf(model: monaco.editor.ITextModel, start: number, end: number): monaco.Range {
  return monaco.Range.fromPositions(model.getPositionAt(start), model.getPositionAt(end));
}

/**
 * Binds a catalog to a model: completion and hover use it, and the file is
 * checked (unknown directives, a missing ";", values off a list) as it
 * changes. Dispose to unbind.
 */
export function bindCatalog(model: monaco.editor.ITextModel, catalog: EditorCatalog | undefined): monaco.IDisposable {
  const key = model.uri.toString();
  if (catalog) catalogs.set(key, catalog);
  else catalogs.delete(key);
  const lint = () => {
    if (model.isDisposed()) return;
    const lang = model.getLanguageId();
    const cat = catalogs.get(key);
    const problems = cat && CATALOG_LANGS.includes(lang) ? lintConf(lang, model.getValue(), cat.entries) : [];
    monaco.editor.setModelMarkers(
      model,
      LINT_OWNER,
      problems.map((p) => {
        const r = rangeOf(model, p.start, p.end);
        return {
          startLineNumber: r.startLineNumber,
          startColumn: r.startColumn,
          endLineNumber: r.endLineNumber,
          endColumn: r.endColumn,
          message: p.message,
          severity: p.severity === "error" ? monaco.MarkerSeverity.Error : monaco.MarkerSeverity.Warning,
          source: cat?.title ?? cat?.project,
        };
      }),
    );
  };
  lint();
  let timer: ReturnType<typeof setTimeout> | undefined;
  const subs = [
    model.onDidChangeContent(() => {
      clearTimeout(timer);
      timer = setTimeout(lint, 300);
    }),
    model.onDidChangeLanguage(lint),
  ];
  return {
    dispose() {
      clearTimeout(timer);
      subs.forEach((s) => s.dispose());
      if (catalogs.get(key) === catalog) catalogs.delete(key);
      if (!model.isDisposed()) monaco.editor.setModelMarkers(model, LINT_OWNER, []);
    },
  };
}

function entryDetail(e: Entry): string {
  const parts = [e.type];
  if (e.default) parts.push(`default ${e.default}${e.unit ? " " + e.unit : ""}`);
  else if (e.default_text) parts.push(`default: ${e.default_text}`);
  if (e.group) parts.push(e.group);
  return parts.join(" · ");
}

/* ---------- freeDiameter, chrony, BIND ---------- */

for (const lang of CATALOG_LANGS) {
  monaco.languages.registerCompletionItemProvider(lang, {
    triggerCharacters: lang === "freediameter" ? ["="] : undefined,
    provideCompletionItems(model, position) {
      const ctx = cursorContext(lang, model.getValue(), model.getOffsetAt(position));
      if (ctx.inComment) return { suggestions: [] };
      const cat = catalogOf(model);
      const entries = cat?.entries ?? [];
      const range = new monaco.Range(position.lineNumber, Math.max(1, position.column - ctx.prefix.length), position.lineNumber, position.column);
      const suggestions: monaco.languages.CompletionItem[] = [];
      if (ctx.atStart) {
        if (lang === "freediameter" && ctx.blocks.length) {
          for (const p of FD_PEER_PARAMS) {
            suggestions.push({ label: p.name, kind: Kind.Property, detail: "ConnectPeer parameter", documentation: p.doc, insertText: p.snippet, insertTextRules: Rule.InsertAsSnippet, range });
          }
        }
        for (const e of statementEntries(lang, entries, ctx.blocks)) {
          const snippet = directiveSnippet(lang, e);
          suggestions.push({
            label: directiveOf(e).name,
            kind: /(^|[^$])\{\s*$/m.test(snippet) ? Kind.Module : e.type === "flag" ? Kind.Keyword : Kind.Property,
            detail: entryDetail(e),
            documentation: { value: hoverMarkdown(e, cat?.title) },
            insertText: snippet,
            insertTextRules: Rule.InsertAsSnippet,
            range,
          });
        }
        // Inside an address list: the built-in lists and the file's own ACLs.
        if (lang === "bind" && ctx.blocks.length && !statementEntries(lang, entries, ctx.blocks).length) {
          const acls = parseConf(model.getValue(), "bind")
            .stmts.filter((s) => s.words[0]?.text === "acl" && s.words[1])
            .map((s) => s.words[1].text.replace(/"/g, ""));
          for (const v of ["any", "none", "localhost", "localnets", ...acls]) {
            suggestions.push({ label: v, kind: Kind.Constant, detail: acls.includes(v) ? "ACL defined in this file" : "built-in address match list", insertText: v, range });
          }
        }
        return { suggestions };
      }
      if (!ctx.directive || ctx.inString) return { suggestions };
      const e = findDirective(lang, entries, ctx.blocks, ctx.directive);
      const afterEquals = lang !== "freediameter" || ctx.words[ctx.words.length - 1] === "=";
      if (e && afterEquals) {
        for (const v of valueChoices(e)) {
          suggestions.push({ label: v, kind: Kind.EnumMember, detail: `${directiveOf(e).name} value${v === e.default ? " (default)" : ""}`, insertText: v, range, sortText: v === e.default ? "0" : "1" + v });
        }
      }
      if (lang === "chrony" && /^(server|pool|peer|refclock|ratelimit|ntsratelimit|cmdratelimit|hwtimestamp|log|leapsecmode)$/.test(ctx.directive)) {
        for (const o of CHRONY_OPTIONS) {
          suggestions.push({
            label: o.name,
            kind: Kind.Keyword,
            detail: `${ctx.directive} option`,
            documentation: o.doc,
            insertText: o.arg ? `${o.name} \${1:${o.arg}}` : o.name,
            insertTextRules: Rule.InsertAsSnippet,
            range,
          });
        }
      }
      return { suggestions };
    },
  });

  monaco.languages.registerHoverProvider(lang, {
    provideHover(model, position) {
      const line = model.getLineContent(position.lineNumber);
      const re = /[\w.-]+/g;
      let m: RegExpExecArray | null;
      while ((m = re.exec(line))) {
        if (m.index < position.column && position.column - 1 <= m.index + m[0].length) break;
      }
      if (!m) return null;
      const word = m[0];
      const range = new monaco.Range(position.lineNumber, m.index + 1, position.lineNumber, m.index + 1 + word.length);
      const ctx = cursorContext(lang, model.getValue(), model.getOffsetAt({ lineNumber: position.lineNumber, column: m.index + 1 }));
      if (ctx.inComment || ctx.inString) return null;
      if (!ctx.atStart) {
        const opt = lang === "chrony" ? CHRONY_OPTIONS.find((o) => o.name === word) : undefined;
        return opt ? { range, contents: [{ value: `**${opt.name}** · ${ctx.directive ?? ""} option\n\n${opt.doc}` }] } : null;
      }
      if (lang === "freediameter" && ctx.blocks.length) {
        const p = FD_PEER_PARAMS.find((x) => x.name.toLowerCase() === word.toLowerCase());
        return p ? { range, contents: [{ value: `**${p.name}** · ConnectPeer parameter\n\n${p.doc}` }] } : null;
      }
      const e = findDirective(lang, entriesOf(model), ctx.blocks, word);
      return e ? { range, contents: [{ value: hoverMarkdown(e, catalogOf(model)?.title) }] } : null;
    },
  });

  monaco.languages.registerDocumentSymbolProvider(lang, {
    displayName: lang,
    provideDocumentSymbols(model) {
      const text = model.getValue();
      const items = lang === "chrony" ? chronyOutline(text) : confOutline(text, lang as "bind" | "freediameter");
      const conv = (it: OutlineItem): monaco.languages.DocumentSymbol => ({
        name: it.name,
        detail: it.detail,
        kind: it.kind === "block" ? SymbolKind.Namespace : it.kind === "flag" ? SymbolKind.Boolean : SymbolKind.Property,
        tags: [],
        range: rangeOf(model, it.start, it.end),
        selectionRange: rangeOf(model, it.nameStart, it.nameEnd),
        children: it.children.map(conv),
      });
      return items.map(conv);
    },
  });
}

/* ---------- the appliance's DNS names, everywhere a value is typed ---------- */

monaco.languages.registerCompletionItemProvider("*", {
  provideCompletionItems(model, position) {
    const lang = model.getLanguageId();
    const before = model.getLineContent(position.lineNumber).slice(0, position.column - 1);
    if (!isValuePosition(lang, before)) return { suggestions: [] };
    const others = monaco.editor.getModels().filter((m) => m !== model && !m.isDisposed());
    const plmns = findPlmns([model.getValue(), ...others.map((m) => m.getValue())]);
    if (!plmns.length) return { suggestions: [] };
    const host = hostnameBefore(before);
    const range = new monaco.Range(position.lineNumber, host.start + 1, position.lineNumber, position.column);
    const suggestions = applianceDnsNames(plmns).map((n, i) => ({
      label: { label: n.name, description: DNS_NAME_LABEL },
      kind: Kind.Reference,
      detail: DNS_NAME_LABEL,
      documentation: {
        value: `The appliance's DNS (BIND) resolves **${n.name}** to the ${n.nf.toUpperCase()} of the ${n.domain === "5gc" ? "5G core" : "EPC"} (PLMN ${n.plmn.mcc}-${n.plmn.mnc}).`,
      },
      // Zone files take absolute names.
      insertText: n.name + (lang === "dns" ? "." : ""),
      filterText: n.name,
      sortText: `~${String(i).padStart(3, "0")}`,
      range,
    }));
    return { suggestions };
  },
});

/* ---------- breadcrumb ---------- */

export type Crumb = { label: string; line: number };

/** The path to the cursor: YAML keys, BIND / freeDiameter blocks, the chrony directive. */
export function breadcrumbAt(model: monaco.editor.ITextModel, pos: monaco.IPosition): Crumb[] {
  const lang = model.getLanguageId();
  if (lang === "yaml") {
    return formatYamlPath(yamlPathAt(model.getLinesContent(), pos.lineNumber - 1, pos.column - 1)).map((s) => ({ label: s.label, line: s.line + 1 }));
  }
  if (CATALOG_LANGS.includes(lang)) {
    return confPathAt(lang, model.getValue(), model.getOffsetAt(pos)).map((s) => ({ label: s.label, line: model.getPositionAt(s.offset).lineNumber }));
  }
  return [];
}

/* ---------- Insert option ---------- */

/** The catalog entries "Insert option" offers for a model's language. */
export function insertableEntries(model: monaco.editor.ITextModel, catalog: EditorCatalog | undefined): Entry[] {
  const lang = model.getLanguageId();
  const entries = usableEntries(catalog?.entries ?? []);
  if (lang === "yaml") return entries.filter((e) => e.key.startsWith("yaml:"));
  if (CATALOG_LANGS.includes(lang)) return entries;
  return [];
}

/** Whether an entry fits where the cursor is (listed first). */
export function fitsCursor(editor: monaco.editor.ICodeEditor): (e: Entry) => boolean {
  const model = editor.getModel();
  const pos = editor.getPosition();
  if (!model || !pos) return () => false;
  const lang = model.getLanguageId();
  if (lang === "yaml") {
    const slot = yamlInsertSlot(model.getLinesContent(), pos.lineNumber - 1, pos.column - 1);
    if (!slot.ctx.length) return () => false;
    return (e) => {
      const path = directiveOf(e).path ?? [];
      return path.length > slot.ctx.length && isPathPrefix(slot.ctx, path);
    };
  }
  const ctx = cursorContext(lang, model.getValue(), model.getOffsetAt({ lineNumber: pos.lineNumber, column: 1 }));
  const fit = new Set(statementEntries(lang, entriesOf(model), ctx.blocks).map((e) => e.key));
  return (e) => fit.has(e.key);
}

type SnippetController = { insert(template: string, opts?: { adjustWhitespace?: boolean; undoStopBefore?: boolean; undoStopAfter?: boolean }): void };

function insertSnippet(editor: monaco.editor.ICodeEditor, range: monaco.IRange, snippet: string, adjustWhitespace: boolean) {
  editor.setSelection(range);
  const ctrl = editor.getContribution("snippetController2") as unknown as SnippetController | null;
  if (ctrl?.insert) ctrl.insert(snippet, { adjustWhitespace, undoStopBefore: true, undoStopAfter: true });
  else editor.executeEdits("insert-option", [{ range, text: snippet.replace(/\$\{\d+(?::([^}]*)|\|([^,|]*)[^}]*)?\}|\$\d/g, "$1$2") }]);
  editor.revealRangeInCenterIfOutsideViewport(range);
  editor.focus();
}

function insertAfterLine(editor: monaco.editor.ICodeEditor, line: number, snippet: string) {
  const model = editor.getModel()!;
  const text = model.getLineContent(line);
  // After "options {": one level deeper.
  const extra = /\{\s*(#.*|\/\/.*)?$/.test(text) ? "\t" : "";
  const col = model.getLineMaxColumn(line);
  insertSnippet(editor, new monaco.Range(line, col, line, col), "\n" + extra + snippet.replace(/\n/g, "\n" + extra), true);
}

/**
 * Inserts an entry at the cursor. YAML gets the key with the right
 * indentation (and the parents the cursor is not in yet); a key the file
 * already has is shown instead, returning a note. freeDiameter, chrony and
 * BIND get the directive line; a BIND statement of another block goes into
 * that block.
 */
export function insertEntry(editor: monaco.editor.ICodeEditor, e: Entry): string | undefined {
  const model = editor.getModel();
  const pos = editor.getPosition();
  if (!model || !pos) return;
  const lang = model.getLanguageId();
  const line = pos.lineNumber;
  if (lang === "yaml") {
    const path = directiveOf(e).path ?? [];
    const lines = model.getLinesContent();
    const plan = planYamlInsert(lines, line - 1, pos.column - 1, path);
    if (plan.kind === "existing") {
      const key = directiveOf(e).name;
      editor.setSelection(new monaco.Range(plan.line + 1, plan.col + 1, plan.line + 1, plan.col + 1 + key.length));
      editor.revealLineInCenter(plan.line + 1);
      editor.focus();
      return `${catalogPathOf(path)} is already in this file (line ${plan.line + 1}).`;
    }
    const toks = plan.toks.map((t) => (t.item ? t : { key: snippetText(t.key) }));
    const snippet = renderYamlPath(toks, plan.indent, yamlValue(e), yamlIndentUnit(lines)).join("\n");
    const at = plan.line + 1;
    if (plan.replace) insertSnippet(editor, new monaco.Range(at, 1, at, model.getLineMaxColumn(at)), snippet, false);
    else if (at <= model.getLineCount()) insertSnippet(editor, new monaco.Range(at, 1, at, 1), snippet + "\n", false);
    else {
      const last = model.getLineCount();
      const col = model.getLineMaxColumn(last);
      insertSnippet(editor, new monaco.Range(last, col, last, col), (col > 1 ? "\n" : "") + snippet, false);
    }
    return;
  }
  if (!CATALOG_LANGS.includes(lang)) return;
  const snippet = directiveSnippet(lang, e);
  const text = model.getValue();
  const blank = !model.getLineContent(line).trim();
  const ctx = cursorContext(lang, text, model.getOffsetAt(blank ? pos : { lineNumber: line, column: model.getLineMaxColumn(line) }));
  const here = () => (blank ? insertSnippet(editor, monaco.Range.fromPositions(pos), snippet, true) : insertAfterLine(editor, line, snippet));
  const outermost = () => {
    // After the top-level statement the cursor is in.
    const offset = model.getOffsetAt(pos);
    const s = parseConf(text, lang as "bind" | "freediameter").stmts.find((x) => x.start <= offset && offset <= x.end);
    return s ? model.getPositionAt(s.end).lineNumber : line;
  };
  if (lang === "freediameter") {
    if (ctx.blocks.length) insertAfterLine(editor, outermost(), snippet);
    else here();
    return;
  }
  if (lang !== "bind") {
    here();
    return;
  }
  const want = directiveOf(e).block;
  const inner = ctx.blocks[ctx.blocks.length - 1] ?? null;
  if (want === inner || (want === "options" && inner === "view")) {
    here();
    return;
  }
  if (want === null) {
    if (ctx.blocks.length) insertAfterLine(editor, outermost(), snippet);
    else here();
    return;
  }
  // Into the file's block of that kind (options { … }), before its "}".
  const block = parseConf(text, "bind").stmts.find((s) => s.words[0]?.text === want && s.blocks > 0);
  if (block) {
    const close = text.lastIndexOf("}", block.end - 1);
    const closeLine = model.getPositionAt(close).lineNumber;
    if (close > block.start && !model.getLineContent(closeLine).slice(0, model.getPositionAt(close).column - 1).trim()) {
      insertAfterLine(editor, closeLine - 1, snippet);
      return;
    }
  }
  if (!ctx.blocks.length) {
    const wrapped = `${want} {\n\t${snippet.replace(/\n/g, "\n\t")}\n};`;
    if (blank) insertSnippet(editor, monaco.Range.fromPositions(pos), wrapped, true);
    else insertAfterLine(editor, line, wrapped);
    return;
  }
  here();
}
