import * as React from "react";
import { useContext, useEffect, useMemo, useRef, useState } from "react";
import {
  AlertTriangle,
  BookOpen,
  ChevronRight,
  Code2,
  ExternalLink,
  FileText,
  Info,
  Lock,
  Plus,
  Search,
  Trash2,
  Wand2,
} from "lucide-react";
import type {
  CatalogEntry,
  Change,
  FileCatalog,
  ModuleState,
  Setting,
  UnsetItem,
} from "@/lib/api";
import { cn } from "@/lib/utils";
import { useRouter } from "@tanstack/react-router";
import { docsForSettingKey } from "@/lib/docs/meta";
import {
  Badge,
  Button,
  Confirm,
  Empty,
  Input,
  Select,
  Switch,
  Tip,
} from "@/components/ui";
import { isSecretKey } from "@/lib/secretkey";
import { yamlRowLabels } from "@/lib/yamllabels";
import { blockSummary, isBlockRow } from "@/lib/settingsblock";
import {
  addEntryChanges,
  entryFields,
  groupEntries,
  keyInEntry,
  nextEntryIndex,
  removeEntryChange,
  type Entry,
} from "@/lib/yamlentries";

export type SettingChange = Change;

/** Catalog documentation of a project, by catalog key. */
export type CatalogDocsMap = Map<string, CatalogEntry>;

type Row =
  | { type: "set"; id: string; s: Setting; doc?: CatalogEntry; label?: string }
  | { type: "unset"; id: string; item: UnsetItem; doc?: CatalogEntry; label?: string };

type Group = {
  id: string;
  title: string;
  rank: number;
  /** First line of the file in the group (file order). */
  order: number;
  kind: string;
  module?: string;
  /** INI section, YAML parent path or redis.conf section of the group. */
  section?: string;
  set: Row[];
  unset: Row[];
};

type Filter = "all" | "set" | "unset" | "changed" | "default" | "managed";

const groupRanks: Record<string, number> = {
  "Script switches": 0,
  "Script values": 1,
  "Script constants": 2,
  Defines: 3,
  Substitutions: 4,
  "Core parameters": 10,
  "DNS parameters": 11,
  "TCP parameters": 12,
  "TLS parameters": 13,
  "SCTP parameters": 14,
  "UDP parameters": 15,
  "Blocklist parameters": 16,
  "Real-time parameters": 17,
  "Custom global parameters": 18,
};

/** Formats whose files take settings the catalog doesn't know. */
const freeFormats = new Set(["yaml", "ini", "redis", "env"]);

const kindOf = (key: string) => key.slice(0, key.indexOf(":"));
const nameOf = (key: string) => key.slice(key.lastIndexOf(":") + 1);
const baseName = (p: string) => p.slice(p.lastIndexOf("/") + 1);

function groupFor(
  kind: string,
  name: string,
  section: string | undefined,
  doc: CatalogEntry | undefined,
  _multiSection: boolean,
): Omit<Group, "set" | "unset" | "order"> {
  if (kind === "modparam" || kind === "loadmodule") {
    const m = kind === "loadmodule" ? baseName(name) : (section ?? "");
    return { id: `module:${m}`, title: m, rank: 30, module: m, kind };
  }
  if (kind === "ini") {
    const sec = section ?? "";
    const topic = doc?.group;
    const head = sec ? `[${sec}]` : "Global";
    // The catalog's topic names the section in words; the raw [section]
    // header stays in the add link and in Advanced mode.
    const title = topic || head;
    return { id: `ini:${sec}|${topic ?? ""}`, title, rank: 40, kind, section: sec };
  }
  if (kind === "yaml") {
    const path = doc?.section ?? section ?? "";
    const title = doc?.group || path || "Top level";
    return { id: `yaml:${title}`, title, rank: 40, kind, section: path };
  }
  if (kind === "redis") {
    const title = doc?.group || section || "Other";
    return { id: `redis:${title}`, title, rank: 40, kind, section: title };
  }
  if (kind === "env") {
    return { id: "env", title: "Variables", rank: 40, kind };
  }
  if (kind === "bind" && section?.startsWith("zone ")) {
    // One group per zone block: zone "5gc.mnc001.mcc001.3gppnetwork.org".
    return { id: `bind:${section}`, title: section, rank: 41, kind, section };
  }
  let title = doc?.group;
  if (!title) {
    if (kind === "define") title = "Defines";
    else if (kind.startsWith("subst")) title = "Substitutions";
    else if (kind === "core") title = "Core parameters";
    else title = kind;
  }
  return { id: `k:${title}`, title, rank: groupRanks[title] ?? 40, kind };
}

/** The parent two YAML paths share: amf.time.t3512 + amf.time.t3402 →
 * amf.time. A list item matches its catalog form (server[0] ~ server[]). */
function commonYAMLParent(a: string, b: string) {
  const pa = a ? a.split(".") : [];
  const pb = b ? b.split(".") : [];
  const out: string[] = [];
  for (let i = 0; i < Math.min(pa.length, pb.length); i++) {
    if (pa[i] === pb[i]) out.push(pa[i]);
    else if (pa[i].replace(/\[\d*\]$/, "") === pb[i].replace(/\[\d*\]$/, "")) out.push(/\[\d+\]$/.test(pa[i]) ? pa[i] : pb[i]);
    else break;
  }
  return out.join(".");
}

/** Labels the YAML rows of a group by their path below what the group's
 * keys share (lib/yamllabels). */
function labelYAMLRows(rows: Row[]) {
  const labels = yamlRowLabels(rows.map((r) => (r.type === "set" ? r.s.key : r.item.key)));
  rows.forEach((r, i) => (r.label = labels[i]));
}

/** A set value that differs from its documented default. */
function fromDefault(r: Row) {
  if (r.type !== "set" || !r.s.enabled || !r.doc?.default) return false;
  return r.s.value.trim().toLowerCase() !== r.doc.default.trim().toLowerCase();
}

function isManaged(r: Row) {
  return r.type === "set" ? !!r.s.managed : !!r.item.managed;
}

function summary(desc?: string) {
  if (!desc) return "";
  const first = desc.split("\n")[0];
  const m = first.match(/^(.{20,220}?[.!?])(\s|$)/);
  const s = m ? m[1] : first;
  return s.length > 220 ? s.slice(0, 217) + "…" : s;
}

function defaultLabel(doc?: CatalogEntry) {
  if (!doc) return "";
  const d = doc.default_text || doc.default || "";
  if (d && doc.unit && /^-?\d+(\.\d+)?$/.test(d)) return `${d} ${doc.unit}`;
  return d;
}

function matches(q: string, ...parts: (string | undefined)[]) {
  return parts.some((p) => p && p.toLowerCase().includes(q));
}

const intRe = /^-?(0x[0-9a-f]+|\d+)$/i;
// MariaDB and Redis take sizes with a unit: 128M, 1gb.
const sizeRe = /^-?\d+[kmgtp]?b?$/i;

function intOK(v: string, format?: string) {
  const t = v.trim();
  return intRe.test(t) || ((format === "ini" || format === "redis") && sizeRe.test(t));
}

/** mariadbGroup maps a MariaDB option-file section to "mysqld", "client" or "". */
function mariadbGroup(section: string) {
  const s = section.toLowerCase();
  if (["client", "mysql", "mariadb-client", "client-mariadb", "client-server"].includes(s)) return "client";
  const base = s.replace(/-\d[\d.]*$/, "");
  if (["mysqld", "server", "mariadb", "mariadbd"].includes(base)) return "mysqld";
  return "";
}

// Names whose values are secrets (as the server masks them).

/* ---------- Lazy rows ---------- */

// Rows mount when they come near the visible part of the list: a file can
// have more than a thousand settings.
const LazyCtx = React.createContext<IntersectionObserver | null>(null);
const lazyShow = new WeakMap<Element, () => void>();

function useLazyObserver(root: HTMLElement | null) {
  const [obs, setObs] = useState<IntersectionObserver | null>(null);
  useEffect(() => {
    if (!root || typeof IntersectionObserver === "undefined") return;
    const o = new IntersectionObserver(
      (entries) => {
        for (const e of entries) {
          if (!e.isIntersecting) continue;
          const show = lazyShow.get(e.target);
          o.unobserve(e.target);
          lazyShow.delete(e.target);
          show?.();
        }
      },
      { root, rootMargin: "600px 0px" },
    );
    setObs(o);
    return () => o.disconnect();
  }, [root]);
  return obs;
}

function Lazy({ eager, children }: { eager: boolean; children: React.ReactNode }) {
  const obs = useContext(LazyCtx);
  const ref = useRef<HTMLDivElement>(null);
  const [shown, setShown] = useState(eager);
  useEffect(() => {
    if (shown) return;
    if (typeof IntersectionObserver === "undefined") {
      setShown(true);
      return;
    }
    const el = ref.current;
    if (!obs || !el) return;
    lazyShow.set(el, () => setShown(true));
    obs.observe(el);
    return () => {
      obs.unobserve(el);
      lazyShow.delete(el);
    };
  }, [obs, shown]);
  if (shown) return <>{children}</>;
  return <div ref={ref} className="h-[46px]" aria-hidden />;
}

/* ---------- Help panel ---------- */

function DocText({ text }: { text: string }) {
  const blocks = text.split("\n\n");
  return (
    <div className="space-y-2">
      {blocks.map((b, i) => {
        const lines = b.split("\n");
        if (lines.every((l) => l.startsWith("    ") || !l.trim())) {
          return (
            <pre
              key={i}
              className="mono overflow-x-auto rounded-md bg-surface-3 px-2.5 py-1.5 text-[11.5px] text-fg"
            >
              {lines.map((l) => l.slice(4)).join("\n")}
            </pre>
          );
        }
        return (
          <p key={i} className="whitespace-pre-wrap">
            {b}
          </p>
        );
      })}
    </div>
  );
}

function FileComment({ text }: { text: string }) {
  const clean = text
    .split("\n")
    .map((l) => l.replace(/^\s*(\/\/+|#+|;+)\s?/, ""))
    .join("\n")
    .trim();
  return (
    <div className="min-w-0">
      <div className="mb-1 text-[11px] font-medium uppercase tracking-wide text-fg-subtle">
        From the file's comments
      </div>
      <p className="whitespace-pre-line break-words">{clean}</p>
    </div>
  );
}

/** "Learn more": the built-in guide page that explains this setting, if any. */
function LearnMore({ settingKey }: { settingKey?: string }) {
  const router = useRouter();
  const page = settingKey ? docsForSettingKey(settingKey)[0] : undefined;
  if (!page) return null;
  return (
    <a
      href={page.path}
      onClick={(e) => {
        if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey) return;
        e.preventDefault();
        router.navigate({ href: page.path });
      }}
      className="mt-3 inline-flex items-center gap-1.5 text-[12.5px] font-medium text-accent hover:underline"
    >
      <BookOpen className="size-3.5" aria-hidden />
      Learn more: {page.title}
    </a>
  );
}

function HelpPanel({
  doc,
  projectTitle,
  setting,
}: {
  doc?: CatalogEntry;
  projectTitle?: string;
  setting?: Setting;
}) {
  // The file's own comment on the setting (a "#" line above it): shown
  // here, in full, rather than on the row.
  const note = setting?.comment ? <FileComment text={setting.comment} /> : null;
  const learn = <LearnMore settingKey={doc?.key ?? setting?.key} />;
  if (!doc) {
    if (note && setting?.kind !== "modparam") {
      return (
        <div className="text-[12.5px] leading-relaxed text-fg-muted">
          {note}
          {learn}
        </div>
      );
    }
    return (
      <div className="grid gap-3 text-[12.5px] text-fg-muted">
        {setting?.kind === "modparam" ? (
          <>
            <span className="mono">{setting.name}</span> is not a parameter of
            the <span className="mono">{setting.section}</span> module in{" "}
            {projectTitle ?? "this version"}: neither its documentation nor its
            source exports it. The service may refuse to start when an unknown
            module parameter is enabled.
          </>
        ) : (
          <>No documentation for this setting in {projectTitle ?? "the settings catalog"}.</>
        )}
        {note}
        {learn}
      </div>
    );
  }
  const def = defaultLabel(doc);
  return (
    <div className="grid gap-3 text-[12.5px] leading-relaxed text-fg-muted md:grid-cols-[1fr_260px]">
      <div className="min-w-0">
        {doc.description ? (
          <DocText text={doc.description} />
        ) : (
          <p>No description upstream.</p>
        )}
        {doc.example && (
          <div className="mt-2">
            <div className="mb-1 text-[11px] font-medium uppercase tracking-wide text-fg-subtle">
              Example
            </div>
            <pre className="mono overflow-x-auto rounded-md bg-surface-3 px-2.5 py-1.5 text-[11.5px] text-fg">
              {doc.example}
            </pre>
          </div>
        )}
        {note && <div className="mt-3">{note}</div>}
        {learn}
      </div>
      <dl className="grid h-fit grid-cols-[88px_minmax(0,1fr)] gap-x-2 gap-y-1 text-[12px]">
        <dt className="text-fg-subtle">Type</dt>
        <dd className="mono text-fg">
          {doc.type}
          {doc.multi ? " (repeatable)" : ""}
          {doc.secret ? " (secret)" : ""}
        </dd>
        <dt className="text-fg-subtle">Default</dt>
        <dd className="mono break-words text-fg">{def || "none"}</dd>
        {doc.values && doc.values.length > 0 && (
          <>
            <dt className="text-fg-subtle">Values</dt>
            <dd className="mono break-words text-fg">
              {doc.values.map((x) => (doc.value_labels?.[x] ? `${x} (${doc.value_labels[x]})` : x)).join(", ")}
            </dd>
          </>
        )}
        {doc.unit && (
          <>
            <dt className="text-fg-subtle">Unit</dt>
            <dd className="mono text-fg">{doc.unit}</dd>
          </>
        )}
        {doc.shipped && (
          <>
            <dt className="text-fg-subtle">EasyOpen5GS</dt>
            <dd className="mono break-words text-fg">{doc.shipped}</dd>
          </>
        )}
        <dt className="text-fg-subtle">On apply</dt>
        <dd className="text-fg">
          {doc.impact === "reload" ? "Service reloads" : doc.impact === "none" ? "No restart" : "Service restarts"}
        </dd>
        {doc.aliases && doc.aliases.length > 0 && (
          <>
            <dt className="text-fg-subtle">Also named</dt>
            <dd className="mono text-fg">{doc.aliases.join(", ")}</dd>
          </>
        )}
        <dt className="text-fg-subtle">Source</dt>
        <dd className="break-words text-fg">
          {doc.url ? (
            <a
              href={doc.url}
              target="_blank"
              rel="noreferrer"
              className="text-accent hover:underline"
            >
              {doc.source || "Documentation"} <ExternalLink className="inline size-3 align-[-1px]" />
            </a>
          ) : (
            doc.source || "—"
          )}
        </dd>
      </dl>
    </div>
  );
}

/* ---------- Value editors ---------- */

function boolPair(v: string): [string, string] {
  const pairs: Record<string, [string, string]> = {
    yes: ["yes", "no"],
    no: ["yes", "no"],
    on: ["on", "off"],
    off: ["on", "off"],
    true: ["true", "false"],
    false: ["true", "false"],
    "1": ["1", "0"],
    "0": ["1", "0"],
  };
  return pairs[v.toLowerCase()] ?? ["true", "false"];
}

/**
 * OnOff picks one of two values. With value "" nothing is picked and the
 * default (placeholder) is drawn greyed with a dashed outline.
 */
function OnOff({
  value,
  pair,
  disabled,
  placeholder,
  onChange,
}: {
  value: string;
  pair: [string, string];
  disabled: boolean;
  placeholder?: string;
  onChange: (v: string) => void;
}) {
  const sel = value === "" ? "" : value.toLowerCase() === pair[0] ? pair[0] : pair[1];
  const label = (v: string) => (v === "1" ? "on" : v === "0" ? "off" : v);
  return (
    <div className="inline-flex rounded-md border border-line bg-surface-2 p-0.5" role="radiogroup">
      {pair.map((p) => {
        const isDefault = !sel && placeholder?.toLowerCase() === p;
        return (
          <button
            key={p}
            type="button"
            role="radio"
            aria-checked={sel === p}
            disabled={disabled}
            title={isDefault ? "Default; not set in the file" : undefined}
            onClick={() => onChange(p)}
            className={cn(
              "inline-flex h-6.5 items-center rounded border border-transparent px-2.5 text-xs font-medium whitespace-nowrap transition-colors disabled:cursor-not-allowed disabled:opacity-40",
              sel === p
                ? "bg-surface text-fg shadow-xs"
                : isDefault
                  ? "border-dashed border-line-strong text-fg-subtle"
                  : "text-fg-muted hover:text-fg",
            )}
          >
            {label(p)}
          </button>
        );
      })}
    </div>
  );
}

type EditorKind = "flag" | "enum" | "bool" | "bool01" | "int" | "text";

/** editorKind picks the control for a value. */
function editorKind(type: string, value: string, doc?: CatalogEntry): EditorKind {
  if (type === "flag") return "flag";
  if (doc?.type === "enum" && doc.values?.length) return "enum";
  if (type === "bool") return "bool";
  if (doc?.type === "bool" && (value === "0" || value === "1" || value === "")) return "bool01";
  if (type === "int" || (doc?.type === "int" && type !== "raw")) return "int";
  return "text";
}

/** unsetKind picks the control for a setting the file doesn't have. */
function unsetKind(doc?: CatalogEntry): EditorKind {
  if (!doc) return "text";
  if (doc.type === "flag") return "flag";
  if (doc.type === "enum" && doc.values?.length) return "enum";
  if (doc.type === "bool") return doc.kind === "modparam" ? "bool01" : "bool";
  if (doc.type === "int") return "int";
  return "text";
}

function unsetPair(doc: CatalogEntry, kind: EditorKind): [string, string] {
  if (kind === "bool01") return ["1", "0"];
  return boolPair(doc.default || (doc.kind === "core" || doc.kind === "redis" ? "yes" : "true"));
}

// A field that shows its unit beside it doesn't repeat it in the placeholder.
function placeholderFor(doc?: CatalogEntry, unitShown?: boolean) {
  const def = unitShown ? doc?.default_text || doc?.default || "" : defaultLabel(doc);
  if (def) return def;
  if (doc?.example) return `e.g. ${doc.example.split("\n")[0]}`;
  return "not set";
}

/**
 * ValueEditor edits a value. With unset, the field starts empty and shows
 * the default greyed; committing a value creates the setting.
 */
function ValueEditor({
  value,
  type,
  doc,
  format,
  unset,
  disabled,
  onDraft,
  onCommit,
}: {
  value: string;
  type: string;
  doc?: CatalogEntry;
  format?: string;
  unset?: boolean;
  disabled: boolean;
  onDraft?: (v: string) => void;
  onCommit: (v: string) => void;
}) {
  const [v, setV] = useState(value);
  // The value last sent: Enter, then the blur that follows (the field is
  // disabled while the change is saved), must not send it twice.
  const sent = useRef<string | null>(null);
  useEffect(() => {
    setV(value);
    sent.current = null;
  }, [value]);
  const set = (nv: string) => {
    setV(nv);
    onDraft?.(nv);
  };
  const kind = unset ? unsetKind(doc) : editorKind(type, value, doc);

  if (kind === "flag") {
    return (
      <span className="text-[12px] text-fg-subtle">
        {unset ? (
          "not defined"
        ) : value ? (
          <span className="mono">{value}</span>
        ) : format === "ini" ? (
          "option without a value"
        ) : (
          "defined"
        )}
      </span>
    );
  }
  if (kind === "bool" || kind === "bool01") {
    const pair = unset && doc ? unsetPair(doc, kind) : kind === "bool01" ? (["1", "0"] as [string, string]) : boolPair(v);
    return (
      <OnOff
        value={v}
        pair={pair}
        disabled={disabled}
        placeholder={unset ? (doc?.default ?? "") : undefined}
        onChange={(nv) => {
          set(nv);
          if (unset || nv !== value) onCommit(nv);
        }}
      />
    );
  }
  if (kind === "enum") {
    const values = doc!.values!;
    const known = values.some((x) => x === value);
    const def = defaultLabel(doc);
    return (
      <Select
        value={v}
        disabled={disabled}
        onChange={(e) => {
          set(e.target.value);
          if (e.target.value !== "" || !unset) onCommit(e.target.value);
        }}
        className={cn("h-7.5 w-auto min-w-48 max-w-full", unset && v === "" && "text-fg-subtle")}
      >
        {unset ? (
          <option value="">{def ? `${def} (default)` : "not set"}</option>
        ) : (
          !known && <option value={value}>{value || "(empty)"}</option>
        )}
        {values.map((x) => (
          <option key={x} value={x}>
            {doc!.value_labels?.[x] ? `${x} — ${doc!.value_labels[x]}` : x}
          </option>
        ))}
      </Select>
    );
  }
  const bad = kind === "int" && v !== value && v.trim() !== "" && !intOK(v, format);
  const commit = () => {
    if (v === value || bad || v === sent.current) return;
    if (unset && v.trim() === "") return;
    sent.current = v;
    onCommit(kind === "int" ? v.trim() : v);
  };
  const placeholder = unset ? placeholderFor(doc, kind === "int" && !!doc?.unit) : undefined;
  // Numbers get a narrow field that still fits the value and its placeholder
  // (a default such as "not sent (…)" or "global.max.peer").
  const intWidth = kind === "int" ? `calc(${Math.max(8, v.length, placeholder?.length ?? 0) + 1}ch + 1.75rem)` : undefined;
  return (
    <div className="flex min-w-0 items-center gap-1.5">
      <Input
        value={v}
        disabled={disabled}
        placeholder={placeholder}
        style={intWidth ? { width: intWidth } : undefined}
        inputMode={kind === "int" && format !== "ini" && format !== "redis" ? "numeric" : undefined}
        onChange={(e) => set(e.target.value)}
        onFocus={() => (sent.current = null)}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === "Enter") commit();
          if (e.key === "Escape") set(value);
        }}
        aria-invalid={bad || undefined}
        className={cn(
          "mono h-7.5 text-[12.5px] placeholder:text-fg-subtle/70",
          kind === "int" ? "min-w-0 max-w-full" : "w-full",
          type === "raw" && "text-info",
          bad && "border-err focus-visible:ring-err/30",
        )}
        spellCheck={false}
      />
      {kind === "int" && doc?.unit && (
        <span className="shrink-0 text-[12px] text-fg-subtle">{doc.unit}</span>
      )}
    </div>
  );
}

/**
 * SecretEditor sets a secret: the value goes to the secret store and the
 * file gets a placeholder. A set secret shows a Change button.
 */
function SecretEditor({
  isSet,
  disabled,
  canSecrets,
  onSave,
}: {
  isSet: boolean;
  disabled: boolean;
  canSecrets: boolean;
  onSave: (v: string) => void;
}) {
  const [editing, setEditing] = useState(false);
  const [v, setV] = useState("");
  const chip = (
    <Tip content="Stored encrypted. Only a placeholder is in the file until it is written; Secrets lists it.">
      <span className="inline-flex h-7.5 items-center gap-1.5 rounded-md border border-warn/30 bg-warn-soft px-2 text-[12px] text-warn">
        <Lock className="size-3" /> secret
      </span>
    </Tip>
  );
  if (!canSecrets || disabled) {
    if (isSet) return chip;
    return (
      <Tip content={canSecrets ? "Not editable here" : "Setting secrets needs the config.advanced permission."}>
        <span className="inline-flex h-7.5 items-center gap-1.5 text-[12px] text-fg-subtle">
          <Lock className="size-3" /> not set
        </span>
      </Tip>
    );
  }
  if (isSet && !editing) {
    return (
      <div className="flex items-center gap-1.5">
        {chip}
        <Button size="sm" variant="ghost" className="h-6.5 px-2 text-[11.5px]" onClick={() => setEditing(true)}>
          Change
        </Button>
      </div>
    );
  }
  const save = () => {
    if (!v) return;
    onSave(v);
    setV("");
    setEditing(false);
  };
  return (
    <form
      className="flex min-w-0 items-center gap-1.5"
      onSubmit={(e) => {
        e.preventDefault();
        save();
      }}
    >
      <Input
        type="password"
        autoComplete="new-password"
        autoFocus={editing}
        value={v}
        placeholder={isSet ? "New value" : "not set"}
        onChange={(e) => setV(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            setV("");
            setEditing(false);
          }
        }}
        className="mono h-7.5 w-64 text-[12.5px] placeholder:text-fg-subtle/70"
      />
      {(v || editing) && (
        <Button size="sm" variant="primary" type="submit" className="h-6.5 px-2 text-[11.5px]" disabled={!v}>
          Save
        </Button>
      )}
      {editing && (
        <Button
          size="sm"
          variant="ghost"
          type="button"
          className="h-6.5 px-2 text-[11.5px]"
          onClick={() => {
            setV("");
            setEditing(false);
          }}
        >
          Cancel
        </Button>
      )}
    </form>
  );
}

/* ---------- Rows ---------- */

function ManagedBadge() {
  const router = useRouter();
  return (
    <Tip
      content={
        <span>
          Core setup sets this; change it there or it is overwritten the next time the core is deployed.{" "}
          <button className="text-accent underline" onClick={() => router.navigate({ to: "/core" })}>
            Open Core setup
          </button>
        </span>
      }
    >
      <Badge tone="info" className="px-1.5 py-0 text-[10.5px]">
        <Wand2 className="size-2.5" /> wizard
      </Badge>
    </Tip>
  );
}

function ConditionChips({ condition }: { condition?: string[] | null }) {
  return (
    <>
      {condition?.map((c) => (
        <Tip
          key={c}
          content={
            c.startsWith("!")
              ? `Only used when ${c.slice(1)} is not defined`
              : `Only used when ${c} is defined`
          }
        >
          <span className="mono rounded bg-surface-3 px-1 text-[10.5px] text-fg-subtle">{c}</span>
        </Tip>
      ))}
    </>
  );
}

// The name column takes at most 32% of a narrow pane, so the value keeps
// room; the value's "default …" marker wraps under it when they don't fit.
const rowGrid =
  "grid grid-cols-[34px_minmax(140px,min(320px,32%))_minmax(0,1fr)_auto] items-center gap-3 px-4 py-1.5";

/** RowToggle is the enable switch of a row, with the reason when it's locked. */
function RowToggle({
  checked,
  disabled,
  reason,
  label,
  onChange,
}: {
  checked: boolean;
  disabled: boolean;
  reason?: string;
  label: string;
  onChange: (v: boolean) => void;
}) {
  const sw = <Switch checked={checked} disabled={disabled} label={label} onCheckedChange={onChange} />;
  return (
    <div className="flex justify-center">
      {reason ? (
        <Tip content={reason}>
          <span className="inline-flex">{sw}</span>
        </Tip>
      ) : (
        sw
      )}
    </div>
  );
}

function RowActions({
  doc,
  open,
  onToggle,
  children,
}: {
  doc?: CatalogEntry;
  open: boolean;
  onToggle: () => void;
  children?: React.ReactNode;
}) {
  return (
    <div className="flex items-center gap-0.5">
      {children ?? <span className="w-[44px]" />}
      <button
        onClick={onToggle}
        className={cn(
          "rounded p-1 text-fg-subtle hover:bg-surface-3 hover:text-fg",
          open && "bg-surface-3 text-fg",
        )}
        title={open ? "Hide help" : "Show help"}
        aria-expanded={open}
      >
        <Info className="size-3.5" />
      </button>
      {doc?.url ? (
        <a
          href={doc.url}
          target="_blank"
          rel="noreferrer"
          className="rounded p-1 text-fg-subtle hover:bg-surface-3 hover:text-accent"
          title="Open the upstream documentation"
        >
          <ExternalLink className="size-3.5" />
        </a>
      ) : (
        <span className="w-[22px]" />
      )}
    </div>
  );
}

/** RowShell lays out every row the same way, set or not. */
function RowShell({
  className,
  dim,
  toggle,
  name,
  sub,
  value,
  marker,
  actions,
  open,
  help,
}: {
  className?: string;
  dim?: boolean;
  toggle: React.ReactNode;
  name: React.ReactNode;
  sub?: React.ReactNode;
  value: React.ReactNode;
  marker?: React.ReactNode;
  actions: React.ReactNode;
  open: boolean;
  help: React.ReactNode;
}) {
  return (
    <div className={cn(className, open && "bg-surface-2/60")}>
      <div className={cn(rowGrid, "min-h-[46px] hover:bg-surface-2/60")}>
        {toggle}
        <div className={cn("min-w-0", dim && "opacity-60")}>
          <div className="flex items-center gap-1.5">{name}</div>
          <div className="mt-0.5 flex min-h-4 min-w-0 items-center gap-1">{sub}</div>
        </div>
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5">
          <div className={cn("min-w-[9.5rem] flex-1", dim && "opacity-60")}>{value}</div>
          {marker}
        </div>
        {actions}
      </div>
      {open && <div className="border-t border-line/60 px-4 py-3 pl-[62px]">{help}</div>}
    </div>
  );
}

function NameButton({
  label,
  doc,
  muted,
  onClick,
}: {
  label: string;
  doc?: CatalogEntry;
  muted?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      onClick={onClick}
      className={cn("mono truncate text-left text-[12.5px] hover:text-accent", muted ? "text-fg-muted" : "text-fg")}
      title={doc?.description ? summary(doc.description) : label}
    >
      {label}
    </button>
  );
}

function SetRow({
  row,
  format,
  canEdit,
  canSecrets,
  open,
  onToggle,
  onChange,
  onJumpToLine,
  projectTitle,
  docsReady,
  moduleKnown,
}: {
  row: Extract<Row, { type: "set" }>;
  format?: string;
  canEdit: boolean;
  canSecrets: boolean;
  open: boolean;
  onToggle: () => void;
  onChange: (c: SettingChange) => void;
  onJumpToLine: (line: number) => void;
  projectTitle?: string;
  docsReady: boolean;
  moduleKnown: boolean;
}) {
  const { s, doc } = row;
  const unknown = docsReady && !doc && s.kind === "modparam" && moduleKnown;
  const def = defaultLabel(doc);
  const isDefault = !!doc?.default && s.value === doc.default;
  const name = s.kind === "loadmodule" ? `loadmodule ${baseName(s.name)}` : (row.label ?? s.name);
  // A switched-off (commented-out) value is edited in place too.
  const editable = canEdit;
  // A secret without a stored value: empty, or a commented-out example
  // ("# requirepass foobared") that must not be switched on as it is.
  const example = !!doc?.secret && !s.secret && (s.value === "" || !s.enabled);
  const secret = !!s.secret || s.value.includes("«secret:") || example;
  // An empty block (upf.pfcp.client: its keys commented out) has no value box.
  const block = isBlockRow(s, doc);
  const lock =
    s.no_toggle ||
    (block ? "A block of settings: set its keys in their own rows, or edit the block in Advanced mode." : undefined) ||
    (example && !s.enabled ? "Type the secret to set it" : undefined);
  return (
    <RowShell
      className={cn(s.changed && "bg-warn-soft/40")}
      dim={!s.enabled}
      open={open}
      toggle={
        <RowToggle
          checked={s.enabled}
          disabled={!canEdit || !!lock}
          reason={lock}
          label={s.enabled ? `Disable ${s.name}` : `Enable ${s.name}`}
          onChange={(en) => onChange({ key: s.key, value: s.value, enabled: en })}
        />
      }
      name={
        <>
          <NameButton label={name} doc={doc} onClick={onToggle} />
          {!s.enabled && <span className="text-[11px] text-fg-subtle">off</span>}
          {s.new && <Badge tone="accent" className="px-1.5 py-0 text-[10.5px]">new</Badge>}
          {s.managed && <ManagedBadge />}
          {s.changed && (
            <Tip content="Applying this draft restarts the service.">
              <Badge tone="warn" className="px-1.5 py-0 text-[10.5px]">restart</Badge>
            </Tip>
          )}
          {unknown && (
            <Tip content={`Not a parameter of the ${s.section} module in ${projectTitle}. The service may refuse to start with it enabled.`}>
              <AlertTriangle className="size-3.5 shrink-0 text-warn" />
            </Tip>
          )}
        </>
      }
      sub={
        <>
          <ConditionChips condition={s.condition} />
          {doc?.description && (
            <span className="truncate text-[11.5px] text-fg-subtle">{summary(doc.description)}</span>
          )}
        </>
      }
      value={
        block ? (
          <span className="min-w-0 truncate text-[12px] text-fg-subtle" title={blockSummary(s.key)}>
            {blockSummary(s.key)}
          </span>
        ) : secret ? (
          <SecretEditor
            isSet={secret && !example}
            disabled={!editable}
            canSecrets={canSecrets}
            onSave={(v) => onChange({ key: s.key, value: v, enabled: s.enabled || example, secret: true })}
          />
        ) : (
          <ValueEditor
            value={s.value}
            type={s.type}
            doc={doc}
            format={format}
            disabled={!editable}
            onCommit={(v) => onChange({ key: s.key, value: v, enabled: s.enabled })}
          />
        )
      }
      marker={
        def && s.type !== "flag" && !secret && !block ? (
          <span
            className={cn("min-w-0 max-w-48 truncate text-[11px]", isDefault ? "text-ok" : "text-fg-subtle")}
            title={`Default: ${def}`}
          >
            {isDefault ? "default" : `default ${def}`}
          </span>
        ) : undefined
      }
      actions={
        <RowActions doc={doc} open={open} onToggle={onToggle}>
          <button
            onClick={() => onJumpToLine(s.line)}
            className="mono w-[44px] rounded px-1 py-0.5 text-right text-[11px] text-fg-subtle hover:bg-surface-3 hover:text-accent"
            title="Show in Advanced mode"
          >
            L{s.line}
          </button>
        </RowActions>
      }
      help={<HelpPanel doc={doc} projectTitle={projectTitle} setting={s} />}
    />
  );
}

function UnsetRow({
  row,
  format,
  canEdit,
  canSecrets,
  open,
  onToggle,
  onChange,
  onOpenFile,
  projectTitle,
}: {
  row: Extract<Row, { type: "unset" }>;
  format?: string;
  canEdit: boolean;
  canSecrets: boolean;
  open: boolean;
  onToggle: () => void;
  onChange: (c: SettingChange) => void;
  onOpenFile?: (path: string) => void;
  projectTitle?: string;
}) {
  const { item, doc } = row;
  const [typed, setTyped] = useState("");
  const name = row.label ?? doc?.name ?? nameOf(item.key);
  const kind = unsetKind(doc);
  const addable = item.addable && canEdit && !!doc;
  const create = (value: string, secret?: boolean) =>
    onChange({ key: item.key, value, enabled: true, create: true, ...(secret ? { secret: true } : {}) });

  // The switch adds the setting with the typed value, else its default.
  let toggleValue: string | undefined;
  let toggleReason: string | undefined;
  if (item.set_in) {
    toggleReason = `Set in ${baseName(item.set_in)}`;
  } else if (!item.addable) {
    toggleReason = item.reason || "Can't be added here; use Advanced mode";
  } else if (doc?.secret) {
    toggleReason = "Type the secret to set it";
  } else if (kind === "flag") {
    toggleValue = "";
  } else if (typed.trim() !== "") {
    toggleValue = typed;
  } else if (kind === "bool" || kind === "bool01") {
    const pair = unsetPair(doc!, kind);
    toggleValue = pair.includes((doc?.default ?? "").toLowerCase()) ? doc!.default!.toLowerCase() : pair[0];
  } else if (doc?.default) {
    toggleValue = doc.default;
  } else if (kind === "enum") {
    toggleValue = doc?.values?.[0];
  } else {
    toggleReason = "Type a value to set it";
  }

  return (
    <RowShell
      open={open}
      toggle={
        <RowToggle
          checked={false}
          disabled={!addable || toggleValue === undefined}
          reason={toggleReason}
          label={kind === "flag" ? `Define ${name}` : `Set ${name}`}
          onChange={(on) => on && toggleValue !== undefined && create(toggleValue)}
        />
      }
      name={
        <>
          <NameButton label={name} doc={doc} muted onClick={onToggle} />
          {item.managed && <ManagedBadge />}
        </>
      }
      sub={
        doc?.description && (
          <span className="truncate text-[11.5px] text-fg-subtle">{summary(doc.description)}</span>
        )
      }
      value={
        item.set_in ? (
          <span className="text-[12px] text-fg-subtle">
            set in{" "}
            <button onClick={() => onOpenFile?.(item.set_in!)} className="mono text-accent hover:underline">
              {baseName(item.set_in)}
            </button>
          </span>
        ) : doc?.secret ? (
          <SecretEditor isSet={false} disabled={!addable} canSecrets={canSecrets} onSave={(v) => create(v, true)} />
        ) : (
          <ValueEditor
            value=""
            type={doc?.type ?? "string"}
            doc={doc}
            format={format}
            unset
            disabled={!addable}
            onDraft={setTyped}
            onCommit={(v) => create(v)}
          />
        )
      }
      marker={
        !item.set_in && (
          <span className="shrink-0 text-[11px] text-fg-subtle" title="Not in this file: the default applies">
            not set
          </span>
        )
      }
      actions={<RowActions doc={doc} open={open} onToggle={onToggle} />}
      help={<HelpPanel doc={doc} projectTitle={projectTitle} />}
    />
  );
}

/* ---------- Adding settings a catalog doesn't list ---------- */

const nameRules: Record<string, { re: RegExp; hint: string }> = {
  ini: { re: /^[A-Za-z0-9_.-]+$/, hint: "letters, digits, . _ -" },
  yaml: { re: /^[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z_][A-Za-z0-9_-]*)*$/, hint: "a key, or a dotted path such as hss.MCC" },
  redis: { re: /^[a-z][a-z0-9-]*$/, hint: "a lower-case directive name" },
  env: { re: /^[A-Za-z_][A-Za-z0-9_]*$/, hint: "letters, digits and _" },
};

function yamlType(v: string) {
  if (/^-?\d+$/.test(v)) return "int";
  if (/^(true|false)$/i.test(v)) return "bool";
  return "string";
}

/**
 * AddSetting adds a setting by name: at the end of a group (INI section,
 * YAML mapping, redis.conf section), a new INI section, or a new top-level
 * YAML key.
 */
function AddSetting({
  format,
  project,
  section,
  prefix,
  newSection,
  label,
  keys,
  canSecrets,
  onChange,
}: {
  format: string;
  project?: string;
  section?: string;
  prefix?: string;
  newSection?: boolean;
  label: string;
  keys: Set<string>;
  canSecrets: boolean;
  onChange: (c: SettingChange) => void;
}) {
  const [open, setOpen] = useState(false);
  const [sec, setSec] = useState("");
  const [name, setName] = useState(prefix ?? "");
  const [value, setValue] = useState("");
  const [err, setErr] = useState("");
  const reset = () => {
    setOpen(false);
    setSec("");
    setName(prefix ?? "");
    setValue("");
    setErr("");
  };
  const n = name.trim();
  const secret = isSecretKey(n);

  const submit = () => {
    const rule = nameRules[format];
    if (newSection && !/^[^[\]\s][^[\]]*$/.test(sec.trim())) return setErr("Type a section name");
    if (!rule.re.test(n)) return setErr(`Name: ${rule.hint}`);
    if (secret && !canSecrets) return setErr("Setting secrets needs the config.advanced permission");
    if (secret && !value) return setErr("Type the secret");
    let ch: SettingChange;
    if (format === "ini") {
      const s = newSection ? sec.trim() : (section ?? "");
      const key = `ini:${s}.${n}`;
      if (keys.has(key)) return setErr(`${n} is already in ${s ? `[${s}]` : "this file"}`);
      ch = { key, value, enabled: true, create: true, kind: "ini", section: s, name: n };
      if (value === "" && project === "mariadb") ch.type = "flag";
    } else if (format === "yaml") {
      const key = `yaml:${n}`;
      if (keys.has(key)) return setErr(`${n} is already in this file`);
      const dot = n.lastIndexOf(".");
      ch = {
        key,
        value,
        enabled: true,
        create: true,
        kind: "yaml",
        section: dot > 0 ? n.slice(0, dot) : "",
        name: n.slice(dot + 1),
        type: secret ? "string" : yamlType(value),
      };
    } else if (format === "redis") {
      // Repeatable directives: one more line.
      let i = 0;
      while (keys.has(i ? `redis:${n}#${i}` : `redis:${n}`)) i++;
      ch = { key: i ? `redis:${n}#${i}` : `redis:${n}`, value, enabled: true, create: true, kind: "redis", section: section ?? "", name: n };
    } else {
      const key = `env:${n}`;
      if (keys.has(key)) return setErr(`${n} is already in this file`);
      ch = { key, value, enabled: true, create: true, kind: "env", name: n };
    }
    if (secret) ch.secret = true;
    onChange(ch);
    reset();
  };

  if (!open) {
    return (
      <button
        onClick={() => setOpen(true)}
        className="ml-[62px] flex items-center gap-1 py-1.5 text-[11.5px] text-fg-subtle hover:text-accent"
      >
        <Plus className="size-3" /> {label}
      </button>
    );
  }
  return (
    <form
      className={cn(rowGrid, "bg-surface-2/40")}
      onSubmit={(e) => {
        e.preventDefault();
        submit();
      }}
    >
      <div />
      <div className="flex min-w-0 items-center gap-1.5">
        {newSection && (
          <Input
            autoFocus
            value={sec}
            onChange={(e) => {
              setSec(e.target.value);
              setErr("");
            }}
            placeholder="section"
            className="mono h-7.5 w-32 text-[12.5px]"
            spellCheck={false}
          />
        )}
        <Input
          autoFocus={!newSection}
          value={name}
          onChange={(e) => {
            setName(e.target.value);
            setErr("");
          }}
          onKeyDown={(e) => e.key === "Escape" && reset()}
          placeholder={format === "yaml" ? "key or parent.key" : "name"}
          className="mono h-7.5 text-[12.5px]"
          spellCheck={false}
        />
      </div>
      <div className="flex min-w-0 items-center gap-2">
        <Input
          type={secret ? "password" : "text"}
          autoComplete={secret ? "new-password" : "off"}
          value={value}
          onChange={(e) => {
            setValue(e.target.value);
            setErr("");
          }}
          onKeyDown={(e) => e.key === "Escape" && reset()}
          placeholder={secret ? "secret value" : "value"}
          className="mono h-7.5 w-full text-[12.5px]"
          spellCheck={false}
        />
        {err && <span className="shrink-0 text-[11.5px] text-err">{err}</span>}
      </div>
      <div className="flex items-center gap-1">
        <Button size="sm" variant="primary" type="submit" className="h-6.5 px-2 text-[11.5px]">
          Add
        </Button>
        <Button size="sm" variant="ghost" type="button" className="h-6.5 px-2 text-[11.5px]" onClick={reset}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

/* ---------- List entries ---------- */

const rowKey = (r: Row) => ({
  key: r.type === "set" ? r.s.key : r.item.key,
  value: r.type === "set" ? r.s.value : undefined,
});

/** EntryCard shows one entry of a list of mappings (a UE pool of
 * upf.session) as one bordered group with its own keys inside. */
function EntryCard({
  entry,
  canEdit,
  onRemove,
  children,
}: {
  entry: Entry<Row>;
  canEdit: boolean;
  onRemove: () => void;
  children: React.ReactNode;
}) {
  const changed = entry.rows.some((r) => r.type === "set" && r.s.changed);
  return (
    <div className="mx-4 my-2 overflow-hidden rounded-md border border-line bg-surface" data-entry={entry.path}>
      <div className="flex items-center gap-2 border-b border-line bg-surface-2/60 px-3 py-1.5">
        <span className="text-[12.5px] font-semibold text-fg">{entry.title}</span>
        <span className="mono text-[11px] text-fg-subtle">{entry.path.slice(entry.path.lastIndexOf(".") + 1)}</span>
        {changed && <Badge tone="warn">changed</Badge>}
        {canEdit && (
          <Tip content="Remove this entry from the draft">
            <button
              onClick={onRemove}
              className="ml-auto rounded p-1 text-fg-subtle hover:bg-surface-3 hover:text-err"
              aria-label={`Remove ${entry.title}`}
            >
              <Trash2 className="size-3.5" />
            </button>
          </Tip>
        )}
      </div>
      <div className="divide-y divide-line/50">{children}</div>
    </div>
  );
}

/** AddEntry adds an entry to a list of mappings: a box per field of the
 * list's existing entries. */
function AddEntry({
  list,
  fields,
  index,
  onAdd,
}: {
  list: string;
  fields: string[];
  index: number;
  onAdd: (changes: SettingChange[]) => void;
}) {
  const [open, setOpen] = useState(false);
  const [vals, setVals] = useState<Record<string, string>>({});
  const [extra, setExtra] = useState("");
  const [err, setErr] = useState("");
  const name = list.slice(list.lastIndexOf(".") + 1);
  const reset = () => {
    setOpen(false);
    setVals({});
    setExtra("");
    setErr("");
  };
  if (!open) {
    return (
      <button
        onClick={() => setOpen(true)}
        className="mx-4 mb-1 flex items-center gap-1 py-1.5 text-[11.5px] text-fg-subtle hover:text-accent"
      >
        <Plus className="size-3" /> Add a {name} entry
      </button>
    );
  }
  const names = fields.length ? fields : ["name"];
  const submit = () => {
    const all = names.map((n) => ({ name: n, value: vals[n] ?? "" }));
    const x = extra.trim();
    if (x) {
      if (!/^[A-Za-z_][\w-]*$/.test(x)) return setErr("Extra key: letters, digits, _ and -");
      all.push({ name: x, value: vals[`+${x}`] ?? "" });
    }
    const changes = addEntryChanges(list, index, all, yamlType) as SettingChange[];
    if (!changes.length) return setErr("Fill in at least one field");
    onAdd(changes);
    reset();
  };
  return (
    <form
      className="mx-4 my-2 rounded-md border border-dashed border-line bg-surface-2/40 p-3"
      onSubmit={(e) => {
        e.preventDefault();
        submit();
      }}
    >
      <div className="mb-2 text-[12px] font-semibold text-fg">New {name} entry</div>
      <div className="grid grid-cols-[minmax(80px,140px)_1fr] items-center gap-x-3 gap-y-1.5">
        {names.map((n, i) => (
          <React.Fragment key={n}>
            <label className="mono text-[12px] text-fg-muted" htmlFor={`add-${list}-${n}`}>
              {n}
            </label>
            <Input
              id={`add-${list}-${n}`}
              autoFocus={i === 0}
              value={vals[n] ?? ""}
              onChange={(e) => {
                setVals((v) => ({ ...v, [n]: e.target.value }));
                setErr("");
              }}
              onKeyDown={(e) => e.key === "Escape" && reset()}
              className="mono h-7.5 text-[12.5px]"
              spellCheck={false}
            />
          </React.Fragment>
        ))}
      </div>
      <div className="mt-2 flex items-center gap-2">
        <Button size="sm" variant="primary" type="submit" className="h-6.5 px-2 text-[11.5px]">
          Add entry
        </Button>
        <Button size="sm" variant="ghost" type="button" className="h-6.5 px-2 text-[11.5px]" onClick={reset}>
          Cancel
        </Button>
        {err && <span className="text-[11.5px] text-err">{err}</span>}
      </div>
    </form>
  );
}

/* ---------- Module header ---------- */

function ModuleHeaderInfo({
  module,
  state,
  doc,
  canEdit,
  onLoad,
}: {
  module: string;
  state?: ModuleState;
  doc?: CatalogEntry;
  canEdit: boolean;
  onLoad: () => void;
}) {
  return (
    <>
      {state?.loaded ? (
        <>
          <ConditionChips condition={state.condition} />
          {!state.here && state.file && (
            <span className="text-[11.5px] text-fg-subtle">loaded in {baseName(state.file)}</span>
          )}
        </>
      ) : (
        <Badge tone="neutral" className="px-1.5 py-0 text-[10.5px]">
          not loaded
        </Badge>
      )}
      {!state?.loaded && canEdit && doc && (
        <Button
          size="sm"
          variant="outline"
          className="h-6 px-2 text-[11.5px]"
          onClick={(e) => {
            e.stopPropagation();
            onLoad();
          }}
        >
          <Plus className="size-3" /> Load {module}
        </Button>
      )}
    </>
  );
}

/* ---------- View ---------- */

export function SettingsView({
  settings,
  format,
  catalog,
  docs,
  docsTitle,
  docsSources,
  docsLoading,
  allModules,
  onAllModulesChange,
  canEdit,
  canSecrets,
  onChange,
  onChangeMany,
  onJumpToLine,
  onOpenFile,
  parseError,
}: {
  settings: Setting[];
  /** The file's settings format: yaml, ini, redis or env. */
  format?: string;
  catalog?: FileCatalog;
  docs?: CatalogDocsMap;
  docsTitle?: string;
  docsSources?: string[];
  docsLoading?: boolean;
  allModules: boolean;
  onAllModulesChange: (v: boolean) => void;
  canEdit: boolean;
  /** May set secrets (config.advanced). */
  canSecrets: boolean;
  onChange: (c: SettingChange) => void;
  /** Several changes in one request (adding an entry of a list). */
  onChangeMany?: (c: SettingChange[]) => void;
  onJumpToLine: (line: number) => void;
  onOpenFile?: (path: string) => void;
  parseError?: string;
}) {
  const [q, setQ] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});
  const [openHelp, setOpenHelp] = useState<Record<string, boolean>>({});
  const [aboutOpen, setAboutOpen] = useState<Record<string, boolean>>({});
  const [removing, setRemoving] = useState<Entry<Row> | null>(null);
  const [scrollEl, setScrollEl] = useState<HTMLDivElement | null>(null);
  const observer = useLazyObserver(scrollEl);

  const docOf = (key?: string) => (key && docs ? docs.get(key) : undefined);
  const modules = useMemo(() => new Map((catalog?.modules ?? []).map((m) => [m.name, m])), [catalog]);
  const hasModules = (catalog?.modules?.length ?? 0) > 0;
  const ql = q.trim().toLowerCase();
  const keys = useMemo(() => new Set(settings.map((s) => s.key)), [settings]);
  const allKeys = useMemo(() => settings.map((s) => s.key), [settings]);

  const all = useMemo(() => {
    // MariaDB reads its options from several sections: options the file
    // doesn't set are listed under the section the file uses for that
    // program ([mariadbd] rather than [mysqld]), where they are added.
    const fileSections = [...new Set(settings.filter((s) => s.kind === "ini").map((s) => s.section ?? ""))];
    const unsetSection = (sec: string) =>
      catalog?.project !== "mariadb" || fileSections.includes(sec)
        ? sec
        : (fileSections.find((f) => mariadbGroup(f) === sec) ?? sec);
    // INI files with several sections name the section in group titles.
    const sections = new Set(fileSections);
    for (const item of catalog?.unset ?? []) {
      const doc = docs?.get(item.doc ?? item.key);
      if (doc?.kind === "ini") sections.add(unsetSection(doc.section ?? ""));
    }
    const multi = sections.size > 1;
    const groups = new Map<string, Group>();
    const put = (g: Omit<Group, "set" | "unset" | "order">, row: Row, line: number) => {
      let e = groups.get(g.id);
      if (!e) {
        e = { ...g, order: Infinity, set: [], unset: [] };
        groups.set(g.id, e);
      } else if (g.kind === "yaml" && e.section !== g.section) {
        // A topic group (NAS timers) spans several parents: new keys go
        // under the parent they share (amf.time), not the first row's.
        e.section = commonYAMLParent(e.section ?? "", g.section ?? "");
      }
      e.order = Math.min(e.order, line);
      (row.type === "set" ? e.set : e.unset).push(row);
    };
    for (const s of settings) {
      const doc = docs?.get(s.doc ?? "");
      put(groupFor(s.kind, s.name, s.section, doc, multi), { type: "set", id: s.key, s, doc }, s.line);
    }
    for (const item of catalog?.unset ?? []) {
      const doc = docs?.get(item.doc ?? item.key);
      const kind = doc?.kind ?? kindOf(item.key);
      const section = kind === "ini" ? unsetSection(doc?.section ?? "") : doc?.section;
      put(
        groupFor(kind, doc?.name ?? nameOf(item.key), section, kind === "ini" && doc ? { ...doc, section } : doc, multi),
        { type: "unset", id: item.key, item, doc },
        Infinity,
      );
    }
    for (const g of groups.values()) {
      g.set.sort((a, b) => {
        const sa = (a as Extract<Row, { type: "set" }>).s;
        const sb = (b as Extract<Row, { type: "set" }>).s;
        const la = sa.kind === "loadmodule" ? 0 : 1;
        const lb = sb.kind === "loadmodule" ? 0 : 1;
        return la - lb || sa.line - sb.line;
      });
      g.unset.sort((a, b) => a.id.localeCompare(b.id));
      if (g.kind === "yaml") labelYAMLRows([...g.set, ...g.unset]);
    }
    // Groups by rank and name; within a rank, in file order,
    // then the groups with nothing set.
    return [...groups.values()].sort(
      (a, b) =>
        a.rank - b.rank ||
        (a.rank === 40 && a.order !== b.order ? (a.order === Infinity ? 1 : b.order === Infinity ? -1 : a.order - b.order) : 0) ||
        a.title.localeCompare(b.title),
    );
  }, [settings, catalog, docs]);

  const counts = useMemo(() => {
    let set = 0;
    let unset = 0;
    for (const g of all) {
      set += g.set.length;
      unset += g.unset.length;
    }
    let nondefault = 0;
    let managed = 0;
    for (const g of all) {
      for (const r of g.set) if (r.type === "set" && fromDefault(r)) nondefault++;
      for (const r of [...g.set, ...g.unset]) if (isManaged(r)) managed++;
    }
    return { set, unset, nondefault, managed, changed: settings.filter((s) => s.changed).length };
  }, [all, settings]);

  const groups = useMemo(() => {
    const keep = (r: Row) => {
      if (filter === "set" && r.type !== "set") return false;
      if (filter === "unset" && r.type !== "unset") return false;
      if (filter === "changed" && (r.type !== "set" || !r.s.changed)) return false;
      if (filter === "default" && (r.type !== "set" || !fromDefault(r))) return false;
      if (filter === "managed" && !isManaged(r)) return false;
      if (!ql) return true;
      if (r.type === "set") {
        return matches(ql, r.s.name, r.s.key, r.s.value, r.s.section, r.s.comment, r.doc?.description);
      }
      return matches(ql, r.doc?.name, r.item.key, r.doc?.description);
    };
    return all
      .map((g) => {
        const titleHit = !!ql && g.title.toLowerCase().includes(ql) && filter === "all";
        return {
          ...g,
          set: titleHit ? g.set : g.set.filter(keep),
          unset: titleHit ? g.unset : g.unset.filter(keep),
        };
      })
      .filter((g) => g.set.length + g.unset.length > 0);
  }, [all, filter, ql]);

  if (parseError) {
    return (
      <Empty icon={<Code2 className="size-6" />} title="This file can't be shown as settings right now">
        <p className="mono mt-1 text-err">{parseError}</p>
        <p className="mt-2">Fix it in Advanced mode.</p>
      </Empty>
    );
  }

  const toggle = (set: React.Dispatch<React.SetStateAction<Record<string, boolean>>>, id: string, def = false) =>
    set((c) => ({ ...c, [id]: !(c[id] ?? def) }));
  const total = counts.set + counts.unset;
  const searching = !!ql || filter !== "all";
  const canAdd = canEdit && !!format && freeFormats.has(format) && !searching;
  const addLabel = (g: Group) =>
    format === "yaml" ? `Add a key under ${g.section || "the top level"}` : format === "ini" ? `Add a setting to [${g.section}]` : "Add a setting";
  // The first rows mount at once; the rest as they scroll into view.
  let eager = 40;

  return (
    <div className="flex h-full flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b border-line px-4 py-2.5">
        <div className="relative">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-fg-subtle" />
          <Input
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder={`Search ${total} setting${total === 1 ? "" : "s"} and their docs…`}
            className="h-7.5 w-80 pl-8"
          />
        </div>
        <Select value={filter} onChange={(e) => setFilter(e.target.value as Filter)} className="h-7.5">
          <option value="all">All settings</option>
          <option value="set">Set in this file ({counts.set})</option>
          {catalog && <option value="unset">Not set ({counts.unset})</option>}
          {catalog && <option value="default">Changed from default ({counts.nondefault})</option>}
          {counts.managed > 0 && <option value="managed">Set by Core setup ({counts.managed})</option>}
          <option value="changed">Changed in draft ({counts.changed})</option>
        </Select>
        {hasModules && (
          <Tip content="Also list the parameters of the modules this instance doesn't load.">
            <label className="flex cursor-pointer items-center gap-2 text-[12.5px] text-fg-muted">
              <Switch checked={allModules} onCheckedChange={onAllModulesChange} label="Show all modules" />
              All modules
            </label>
          </Tip>
        )}
        <div className="ml-auto flex items-center gap-3 text-[12px] text-fg-subtle">
          {docsTitle && (
            <Tip
              content={
                <div className="max-w-sm space-y-1">
                  <div>Settings catalog generated from the upstream sources:</div>
                  {docsSources?.map((s) => (
                    <div key={s} className="mono break-all text-[11px]">
                      {s}
                    </div>
                  ))}
                </div>
              }
            >
              <span className="inline-flex items-center gap-1">
                <BookOpen className="size-3.5" /> {docsTitle}
              </span>
            </Tip>
          )}
          {docsLoading && <span>Loading docs…</span>}
          <span>Changes go to the draft; nothing is live until you apply.</span>
        </div>
      </div>
      <LazyCtx.Provider value={observer}>
        <div ref={setScrollEl} className="min-h-0 flex-1 overflow-y-auto">
          {groups.length === 0 && (
            <Empty title={total ? "No settings match" : "No settings found in this file"}>
              {!total && (canAdd ? "Add one below, or edit the file in Advanced mode." : "Edit it in Advanced mode.")}
            </Empty>
          )}
          {groups.map((g) => {
            const on = g.set.filter((r) => r.type === "set" && r.s.enabled).length;
            const off = g.set.length - on;
            const changed = g.set.some((r) => r.type === "set" && r.s.changed);
            // Groups with nothing switched on start collapsed, unless searching.
            const startCollapsed = !searching && on === 0 && !changed;
            const isCollapsed = searching ? !!collapsed[g.id] : (collapsed[g.id] ?? startCollapsed);
            const modDoc = g.module ? docOf(`loadmodule:${g.module}`) : undefined;
            const modState = g.module ? modules.get(g.module) : undefined;
            const rows = isCollapsed ? [] : [...g.set, ...g.unset];
            const items = g.kind === "yaml" ? groupEntries(rows, rowKey) : rows.map((row) => ({ type: "row" as const, row }));
            const lastOfList = new Map<string, string>();
            for (const it of items) if (it.type === "entry") lastOfList.set(it.list, it.path);
            const renderRow = (r: Row) =>
              (
                        r.type === "set" ? (
                    <SetRow
                      row={r}
                      format={format}
                      canEdit={canEdit}
                      canSecrets={canSecrets}
                      open={!!openHelp[r.id]}
                      onToggle={() => toggle(setOpenHelp, r.id)}
                      onChange={onChange}
                      onJumpToLine={onJumpToLine}
                      projectTitle={docsTitle}
                      docsReady={!!docs}
                      moduleKnown={!!docs?.get(`loadmodule:${r.s.section}`)}
                    />
                  ) : (
                    <UnsetRow
                      row={r}
                      format={format}
                      canEdit={canEdit}
                      canSecrets={canSecrets}
                      open={!!openHelp[r.id]}
                      onToggle={() => toggle(setOpenHelp, r.id)}
                      onChange={onChange}
                      onOpenFile={onOpenFile}
                      projectTitle={docsTitle}
                    />
                  )
              );
            return (
              <section key={g.id} className="border-b border-line/70">
                <div className="sticky top-0 z-10 flex w-full items-center gap-2 bg-surface/95 px-4 py-2 backdrop-blur">
                  <button
                    onClick={() => toggle(setCollapsed, g.id, startCollapsed)}
                    className="flex min-w-0 items-center gap-2 text-left"
                    aria-expanded={!isCollapsed}
                  >
                    <ChevronRight
                      className={cn("size-3.5 text-fg-subtle transition-transform", !isCollapsed && "rotate-90")}
                    />
                    {g.module && <FileText className="size-3.5 text-fg-subtle" />}
                    <span className={cn("text-[12.5px] font-semibold text-fg", g.module && "mono")}>{g.title}</span>
                    <span className="text-[12px] text-fg-subtle">
                      {[on > 0 && `${on} on`, off > 0 && `${off} off`, g.unset.length > 0 && `${g.unset.length} not set`]
                        .filter(Boolean)
                        .join(" · ")}
                    </span>
                  </button>
                  {changed && <Badge tone="warn">changed</Badge>}
                  {g.module && (
                    <ModuleHeaderInfo
                      module={g.module}
                      state={modState}
                      doc={modDoc}
                      canEdit={canEdit}
                      onLoad={() =>
                        onChange({ key: `loadmodule:${g.module}`, value: "", enabled: true, create: true })
                      }
                    />
                  )}
                  {modDoc && (
                    <div className="ml-auto flex items-center gap-0.5">
                      {modDoc.description && (
                        <button
                          onClick={() => toggle(setAboutOpen, g.id)}
                          className={cn(
                            "rounded px-1.5 py-0.5 text-[11.5px] text-fg-subtle hover:bg-surface-3 hover:text-fg",
                            aboutOpen[g.id] && "bg-surface-3 text-fg",
                          )}
                        >
                          About
                        </button>
                      )}
                      {modDoc.url && (
                        <a
                          href={modDoc.url}
                          target="_blank"
                          rel="noreferrer"
                          className="rounded p-1 text-fg-subtle hover:bg-surface-3 hover:text-accent"
                          title={`${g.module} module documentation`}
                        >
                          <ExternalLink className="size-3.5" />
                        </a>
                      )}
                    </div>
                  )}
                </div>
                {aboutOpen[g.id] && modDoc?.description && (
                  <div className="mx-4 mb-2 rounded-md border border-line bg-surface-2 px-3 py-2.5 text-[12.5px] leading-relaxed text-fg-muted">
                    <DocText text={modDoc.description} />
                  </div>
                )}
                {!isCollapsed && (
                  <div className="pb-1">
                    {items.map((it) =>
                      it.type === "row" ? (
                        <Lazy key={it.row.id} eager={eager-- > 0}>
                          {renderRow(it.row)}
                        </Lazy>
                      ) : (
                        <React.Fragment key={it.path}>
                          <EntryCard entry={it} canEdit={canEdit && !searching} onRemove={() => setRemoving(it)}>
                            {it.rows.map((r) => (
                              <Lazy key={r.id} eager={eager-- > 0}>
                                {renderRow({ ...r, label: keyInEntry(rowKey(r).key, it.path) })}
                              </Lazy>
                            ))}
                          </EntryCard>
                          {canAdd && onChangeMany && lastOfList.get(it.list) === it.path && (
                            <AddEntry
                              list={it.list}
                              fields={entryFields(allKeys, it.list)}
                              index={nextEntryIndex(allKeys, it.list)}
                              onAdd={onChangeMany}
                            />
                          )}
                        </React.Fragment>
                      ),
                    )}
                    {canAdd && g.kind === format && (
                      <AddSetting
                        format={format!}
                        project={catalog?.project}
                        section={g.section}
                        prefix={format === "yaml" && g.section ? `${g.section}.` : undefined}
                        label={addLabel(g)}
                        keys={keys}
                        canSecrets={canSecrets}
                        onChange={onChange}
                      />
                    )}
                  </div>
                )}
              </section>
            );
          })}
          {canAdd && (format === "ini" || format === "yaml" || groups.length === 0) && (
            <div className="py-1">
              <AddSetting
                format={format!}
                project={catalog?.project}
                newSection={format === "ini"}
                label={
                  format === "ini" ? "Add a section" : format === "yaml" ? "Add a top-level key" : "Add a setting"
                }
                keys={keys}
                canSecrets={canSecrets}
                onChange={onChange}
              />
            </div>
          )}
        </div>
      </LazyCtx.Provider>
      <Confirm
        open={!!removing}
        onOpenChange={(v) => !v && setRemoving(null)}
        title={`Remove ${removing?.title ?? "this entry"}?`}
        danger
        confirmLabel="Remove"
        onConfirm={() => {
          if (removing) onChange(removeEntryChange(removing.path) as SettingChange);
          setRemoving(null);
        }}
      >
        Removes the whole entry ({removing?.path}) from the draft. The live file isn't affected until you apply.
      </Confirm>
    </div>
  );
}
