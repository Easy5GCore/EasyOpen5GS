// The slim toolbar above the Advanced editor: the cursor's path, the
// problems, Insert option, Format, Find / replace and Diff vs deployed.
import { Fragment, useEffect, useMemo, useRef, useState } from "react";
import { DropdownMenu as RMenu, Popover as RPopover } from "radix-ui";
import { ChevronRight, CircleCheck, CircleX, GitCompareArrows, Info, Plus, Search, TriangleAlert, WandSparkles } from "lucide-react";
import { Button, Input, Tip } from "@/components/ui";
import { cn } from "@/lib/utils";
import { directiveOf, searchEntries, type Entry } from "@/lib/editorcatalog";
import type { Crumb } from "./intel";
import type { monaco } from "./setup";

const iconBtn = "h-6 gap-1 px-1.5 text-[11.5px] font-normal text-fg-muted hover:text-fg";

function Breadcrumb({ crumbs, onJump }: { crumbs: Crumb[]; onJump: (line: number) => void }) {
  return (
    <nav aria-label="Cursor path" className="mono flex min-w-0 flex-1 items-center overflow-hidden text-[11.5px] text-fg-muted">
      {crumbs.map((c, i) => (
        <Fragment key={i}>
          {i > 0 && <ChevronRight className="size-3 shrink-0 text-fg-subtle" aria-hidden />}
          <button
            type="button"
            onClick={() => onJump(c.line)}
            title={`Line ${c.line}`}
            className={cn("max-w-[16rem] shrink truncate rounded px-1 py-0.5 hover:bg-surface-3 hover:text-fg", i === crumbs.length - 1 && "text-fg")}
          >
            {c.label}
          </button>
        </Fragment>
      ))}
    </nav>
  );
}

const SEVERITY = { error: 8, warning: 4, info: 2 };

function MarkerIcon({ severity }: { severity: number }) {
  if (severity >= SEVERITY.error) return <CircleX className="size-3.5 shrink-0 text-err" aria-label="Error" />;
  if (severity >= SEVERITY.warning) return <TriangleAlert className="size-3.5 shrink-0 text-warn" aria-label="Warning" />;
  return <Info className="size-3.5 shrink-0 text-info" aria-label="Info" />;
}

function Problems({ markers, onJump }: { markers: monaco.editor.IMarker[]; onJump: (m: monaco.editor.IMarker) => void }) {
  const errors = markers.filter((m) => m.severity >= SEVERITY.error).length;
  const warnings = markers.filter((m) => m.severity >= SEVERITY.warning && m.severity < SEVERITY.error).length;
  if (!markers.length) {
    return (
      <span className="inline-flex h-6 items-center gap-1 px-1.5 text-[11.5px] text-fg-subtle">
        <CircleCheck className="size-3.5 text-ok" aria-hidden /> No problems
      </span>
    );
  }
  return (
    <RMenu.Root>
      <RMenu.Trigger asChild>
        <Button variant="ghost" size="sm" className={iconBtn} title="Problems in this file">
          {errors > 0 && (
            <span className="inline-flex items-center gap-1 text-err">
              <CircleX className="size-3.5" aria-hidden /> {errors}
            </span>
          )}
          {warnings > 0 && (
            <span className="inline-flex items-center gap-1 text-warn">
              <TriangleAlert className="size-3.5" aria-hidden /> {warnings}
            </span>
          )}
          {!errors && !warnings && (
            <span className="inline-flex items-center gap-1 text-info">
              <Info className="size-3.5" aria-hidden /> {markers.length}
            </span>
          )}
          <span className="sr-only">problems</span>
        </Button>
      </RMenu.Trigger>
      <RMenu.Portal>
        <RMenu.Content align="end" sideOffset={4} className="z-50 max-h-80 w-[30rem] max-w-[90vw] overflow-y-auto rounded-lg border border-line bg-surface p-1 text-[12.5px] shadow-lg">
          <RMenu.Label className="px-2.5 py-1 label-caps">
            {markers.length} problem{markers.length > 1 ? "s" : ""}
          </RMenu.Label>
          {markers.map((m, i) => (
            <RMenu.Item
              key={i}
              onSelect={() => onJump(m)}
              className="flex cursor-pointer items-start gap-2 rounded-md px-2.5 py-1.5 outline-none data-[highlighted]:bg-surface-3"
            >
              <MarkerIcon severity={m.severity} />
              <span className="min-w-0 flex-1">
                <span className="text-fg">{m.message}</span>
                <span className="mono ml-2 text-[11px] text-fg-subtle">
                  Ln {m.startLineNumber}, Col {m.startColumn}
                </span>
              </span>
            </RMenu.Item>
          ))}
        </RMenu.Content>
      </RMenu.Portal>
    </RMenu.Root>
  );
}

function firstSentence(s?: string) {
  const text = (s ?? "").replace(/^Syntax:.*$/m, "").replace(/\s+/g, " ").trim();
  const m = /^(.{0,160}?[.!?])(\s|$)/.exec(text);
  return m ? m[1] : text.slice(0, 160);
}

const MAX_RESULTS = 200;

function InsertPicker({
  open,
  onOpenChange,
  entries,
  prefer,
  onPick,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  entries: Entry[];
  prefer: (e: Entry) => boolean;
  onPick: (e: Entry) => void;
}) {
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const listRef = useRef<HTMLDivElement>(null);
  const results = useMemo(() => (open ? searchEntries(entries, query, prefer) : []), [open, entries, query, prefer]);
  const shown = results.slice(0, MAX_RESULTS);

  useEffect(() => {
    if (open) {
      setQuery("");
      setActive(0);
    }
  }, [open]);
  useEffect(() => setActive(0), [query]);
  useEffect(() => {
    listRef.current?.querySelector(`[data-index="${active}"]`)?.scrollIntoView({ block: "nearest" });
  }, [active]);

  const pick = (e: Entry | undefined) => {
    if (!e) return;
    onOpenChange(false);
    // After the popover lets go of the focus.
    setTimeout(() => onPick(e), 0);
  };

  return (
    <RPopover.Root open={open} onOpenChange={onOpenChange}>
      <Tip content="Insert a documented option at the cursor (Ctrl+Alt+I)">
        <RPopover.Trigger asChild>
          <Button variant="ghost" size="sm" className={iconBtn}>
            <Plus className="size-3.5" aria-hidden /> Insert option
          </Button>
        </RPopover.Trigger>
      </Tip>
      <RPopover.Portal>
        <RPopover.Content
          align="end"
          sideOffset={4}
          onCloseAutoFocus={(ev) => ev.preventDefault()}
          className="z-50 flex max-h-[min(28rem,70vh)] w-[32rem] max-w-[92vw] flex-col overflow-hidden rounded-lg border border-line bg-surface shadow-lg"
        >
          <div className="border-b border-line p-2">
            <Input
              autoFocus
              value={query}
              onChange={(ev) => setQuery(ev.target.value)}
              placeholder="Search options by name or description"
              aria-label="Search options"
              aria-controls="insert-option-list"
              onKeyDown={(ev) => {
                if (ev.key === "ArrowDown") {
                  ev.preventDefault();
                  setActive((a) => Math.min(a + 1, shown.length - 1));
                } else if (ev.key === "ArrowUp") {
                  ev.preventDefault();
                  setActive((a) => Math.max(a - 1, 0));
                } else if (ev.key === "Enter") {
                  ev.preventDefault();
                  pick(shown[active]);
                }
              }}
            />
          </div>
          <div ref={listRef} id="insert-option-list" role="listbox" aria-label="Options" className="min-h-0 flex-1 overflow-y-auto py-1">
            {shown.map((e, i) => {
              const d = directiveOf(e);
              const where = e.kind === "yaml" ? e.key.replace(/^yaml:/, "") : d.block ? `${d.block} { }` : e.group;
              return (
                <button
                  key={e.key}
                  type="button"
                  role="option"
                  data-index={i}
                  aria-selected={i === active}
                  onMouseMove={() => setActive(i)}
                  onClick={() => pick(e)}
                  className={cn("flex w-full flex-col gap-0.5 px-3 py-1.5 text-left", i === active ? "bg-accent-soft" : "hover:bg-surface-2")}
                >
                  <span className="flex w-full min-w-0 items-baseline gap-2">
                    <span className="mono shrink-0 text-[12.5px] font-medium text-fg">{d.name}</span>
                    {where && <span className="mono min-w-0 truncate text-[11px] text-fg-subtle">{where}</span>}
                    <span className="ml-auto shrink-0 text-[11px] text-fg-subtle">
                      {e.type}
                      {e.default ? ` · ${e.default}` : ""}
                    </span>
                  </span>
                  {e.description && <span className="line-clamp-1 text-[11.5px] text-fg-muted">{firstSentence(e.description)}</span>}
                </button>
              );
            })}
            {!shown.length && <p className="px-3 py-6 text-center text-[12.5px] text-fg-muted">No option matches “{query}”.</p>}
          </div>
          <div className="flex items-center gap-3 border-t border-line px-3 py-1.5 text-[11px] text-fg-subtle">
            <span>
              <kbd>↑</kbd> <kbd>↓</kbd> choose
            </span>
            <span>
              <kbd>Enter</kbd> insert
            </span>
            <span className="ml-auto">
              {results.length > MAX_RESULTS ? `${MAX_RESULTS} of ${results.length}, refine the search` : `${results.length} option${results.length === 1 ? "" : "s"}`}
            </span>
          </div>
        </RPopover.Content>
      </RPopover.Portal>
    </RPopover.Root>
  );
}

export function EditorToolbar({
  crumbs,
  onJump,
  markers,
  showProblems,
  onProblem,
  insert,
  onFormat,
  onFind,
  diff,
}: {
  crumbs: Crumb[];
  onJump: (line: number) => void;
  markers: monaco.editor.IMarker[];
  /** The language is checked: show "No problems" too. */
  showProblems: boolean;
  onProblem: (m: monaco.editor.IMarker) => void;
  insert?: { open: boolean; onOpenChange: (open: boolean) => void; entries: Entry[]; prefer: (e: Entry) => boolean; onPick: (e: Entry) => void };
  onFormat?: () => void;
  onFind: () => void;
  diff?: { active: boolean; onToggle: () => void };
}) {
  return (
    <div className="flex h-8 shrink-0 items-center gap-1 border-b border-line bg-surface-2/60 px-2">
      <Breadcrumb crumbs={crumbs} onJump={onJump} />
      <div className="ml-auto flex shrink-0 items-center gap-0.5">
        {(showProblems || markers.length > 0) && <Problems markers={markers} onJump={onProblem} />}
        {insert && <InsertPicker {...insert} />}
        {onFormat && (
          <Tip content="Format document (Shift+Alt+F)">
            <Button variant="ghost" size="sm" className={iconBtn} onClick={onFormat}>
              <WandSparkles className="size-3.5" aria-hidden /> Format
            </Button>
          </Tip>
        )}
        <Tip content="Find and replace (Ctrl+F, Ctrl+H)">
          <Button variant="ghost" size="sm" className={iconBtn} onClick={onFind} aria-label="Find and replace">
            <Search className="size-3.5" aria-hidden />
          </Button>
        </Tip>
        {diff && (
          <Tip content={diff.active ? "Back to editing" : "Compare this buffer with the deployed file"}>
            <Button
              variant={diff.active ? "secondary" : "ghost"}
              size="sm"
              className={cn(iconBtn, diff.active && "text-accent hover:text-accent")}
              onClick={diff.onToggle}
              aria-pressed={diff.active}
            >
              <GitCompareArrows className="size-3.5" aria-hidden /> Diff vs deployed
            </Button>
          </Tip>
        )}
      </div>
    </div>
  );
}
