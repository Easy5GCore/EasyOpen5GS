import { useCallback, useEffect, useRef, useState } from "react";
import Editor, { DiffEditor, type DiffOnMount, type OnMount } from "@monaco-editor/react";
import { toast } from "sonner";
import "./setup";
import { bindCatalog, breadcrumbAt, decorateSecrets, fitsCursor, insertEntry, insertableEntries, monaco, setYamlSchema, type Crumb, type EditorCatalog } from "./setup";
import { EditorToolbar } from "./toolbar";
import { Spinner } from "@/components/ui";
import { cn } from "@/lib/utils";
import { useTheme } from "@/lib/theme";
import { diffModelPaths, releaseDiffModels } from "@/lib/diffmodels";
import type { Entry } from "@/lib/editorcatalog";

export type { EditorCatalog };

const common: monaco.editor.IStandaloneEditorConstructionOptions = {
  fontFamily:
    "ui-monospace, SFMono-Regular, 'Cascadia Mono', 'Segoe UI Mono', Menlo, Consolas, monospace",
  fontSize: 13,
  lineHeight: 20,
  minimap: { enabled: true, scale: 1, renderCharacters: false },
  scrollBeyondLastLine: false,
  renderWhitespace: "boundary",
  smoothScrolling: true,
  automaticLayout: true,
  tabSize: 4,
  padding: { top: 8 },
  stickyScroll: { enabled: true },
  bracketPairColorization: { enabled: true },
};

// The Advanced editor's extras: guides, value completion inside quotes
// (host names in freeDiameter's "…"), widgets free of clipping parents.
const editing: monaco.editor.IStandaloneEditorConstructionOptions = {
  guides: { indentation: true, highlightActiveIndentation: true, bracketPairs: "active" },
  folding: true,
  showFoldingControls: "mouseover",
  quickSuggestions: { other: true, comments: false, strings: true },
  suggest: { showStatusBar: true, preview: true },
  hover: { delay: 350 },
  fixedOverflowWidgets: true,
  renderLineHighlight: "all",
};

// Languages whose problems are reported (YAML by monaco-yaml, the others
// from the catalog), so "No problems" means something.
const CHECKED = new Set(["yaml", "json", "freediameter", "chrony", "bind"]);
// Languages with a formatter (monaco-yaml, Monaco's JSON service).
const FORMATTED = new Set(["yaml", "json"]);

const severityOrder = (m: monaco.editor.IMarker) => -m.severity * 1e7 + m.startLineNumber;

/**
 * The Advanced editor. catalog drives completion, hover, checks and Insert
 * option for freeDiameter, chrony and BIND files (and Insert option for
 * YAML); schema (a JSON Schema) drives YAML completion, hover and
 * validation; original (the deployed file) enables Diff vs deployed.
 */
export function CodeEditor({
  value,
  language,
  onChange,
  readOnly,
  path,
  revealLine,
  onSave,
  catalog,
  schema,
  original,
  toolbar = true,
}: {
  value: string;
  language: string;
  onChange?: (v: string) => void;
  readOnly?: boolean;
  path?: string;
  revealLine?: number;
  onSave?: () => void;
  /** The settings catalog of the file's project. */
  catalog?: EditorCatalog;
  /** JSON Schema (draft-07) of a YAML file. */
  schema?: unknown;
  /** The deployed file, for Diff vs deployed. */
  original?: string;
  /** Show the toolbar (path, problems, Insert option, Format, Find, Diff). */
  toolbar?: boolean;
}) {
  const [theme] = useTheme();
  const editorRef = useRef<monaco.editor.IStandaloneCodeEditor | null>(null);
  const [editor, setEditor] = useState<monaco.editor.IStandaloneCodeEditor | null>(null);
  const [model, setModel] = useState<monaco.editor.ITextModel | null>(null);
  const [crumbs, setCrumbs] = useState<Crumb[]>([]);
  const [markers, setMarkers] = useState<monaco.editor.IMarker[]>([]);
  const [pickerOpen, setPickerOpen] = useState(false);
  const [showDiff, setShowDiff] = useState(false);
  const saveRef = useRef(onSave);
  saveRef.current = onSave;

  const onMount: OnMount = (ed) => {
    editorRef.current = ed;
    setEditor(ed);
    setModel(ed.getModel());
    ed.onDidChangeModel(() => setModel(ed.getModel()));
    ed.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, () => saveRef.current?.());
    if (revealLine) {
      ed.revealLineInCenter(revealLine);
      ed.setPosition({ lineNumber: revealLine, column: 1 });
    }
  };

  useEffect(() => {
    const ed = editorRef.current;
    if (ed && revealLine) {
      ed.revealLineInCenter(revealLine);
      ed.setPosition({ lineNumber: revealLine, column: 1 });
      ed.focus();
    }
  }, [revealLine]);

  useEffect(() => (editor && model ? decorateSecrets(editor) : undefined), [editor, model]);

  // YAML: the file's JSON Schema.
  useEffect(() => {
    if (!model || language !== "yaml") return;
    const uri = model.uri.toString();
    setYamlSchema(uri, schema);
    return () => setYamlSchema(uri, undefined);
  }, [model, language, schema]);

  // The catalog: completion, hover, checks.
  useEffect(() => {
    if (!model) return;
    const binding = bindCatalog(model, catalog);
    return () => binding.dispose();
  }, [model, catalog]);

  // The path to the cursor.
  useEffect(() => {
    if (!editor || !toolbar) return;
    let frame = 0;
    let last = "";
    const update = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        const m = editor.getModel();
        const p = editor.getPosition();
        const next = m && p ? breadcrumbAt(m, p) : [];
        const key = JSON.stringify(next);
        if (key !== last) {
          last = key;
          setCrumbs(next);
        }
      });
    };
    update();
    const subs = [editor.onDidChangeCursorPosition(update), editor.onDidChangeModelLanguage(update), editor.onDidChangeModel(update)];
    return () => {
      cancelAnimationFrame(frame);
      subs.forEach((s) => s.dispose());
    };
  }, [editor, toolbar]);

  // The model's problems (every owner: monaco-yaml, the catalog checks, JSON).
  useEffect(() => {
    if (!model) return;
    const uri = model.uri.toString();
    const read = () =>
      setMarkers(
        monaco.editor
          .getModelMarkers({ resource: model.uri })
          .filter((m) => m.severity >= monaco.MarkerSeverity.Info)
          .sort((a, b) => severityOrder(a) - severityOrder(b)),
      );
    read();
    const sub = monaco.editor.onDidChangeMarkers((uris) => {
      if (uris.some((u) => u.toString() === uri)) read();
    });
    return () => sub.dispose();
  }, [model]);

  const entries = model ? insertableEntries(model, catalog) : [];
  const canInsert = toolbar && !readOnly && entries.length > 0;

  // Ctrl+Alt+I and the context menu open Insert option.
  useEffect(() => {
    if (!editor || !canInsert) return;
    const action = editor.addAction({
      id: "easyopen5gs.insertOption",
      label: "Insert option…",
      keybindings: [monaco.KeyMod.CtrlCmd | monaco.KeyMod.Alt | monaco.KeyCode.KeyI],
      contextMenuGroupId: "1_modification",
      contextMenuOrder: 0,
      run: () => setPickerOpen(true),
    });
    return () => action.dispose();
  }, [editor, canInsert]);

  const jumpTo = useCallback(
    (range: monaco.IRange) => {
      if (!editor) return;
      editor.setSelection(range);
      editor.revealRangeInCenterIfOutsideViewport(range);
      editor.focus();
    },
    [editor],
  );

  // Options that fit the cursor's place come first; worked out once per
  // opening (the cursor does not move while the picker is open).
  const [preferFn, setPreferFn] = useState<(e: Entry) => boolean>(() => () => false);
  useEffect(() => {
    if (pickerOpen && editor) setPreferFn(() => fitsCursor(editor));
  }, [pickerOpen, editor]);

  const canDiff = original !== undefined && original !== value;
  const diffing = showDiff && canDiff;

  return (
    <div className="flex h-full min-h-0 flex-col">
      {toolbar && (
        <EditorToolbar
          crumbs={crumbs}
          onJump={(line) => jumpTo(new monaco.Range(line, 1, line, 1))}
          markers={markers}
          showProblems={CHECKED.has(language)}
          onProblem={(m) => {
            setShowDiff(false);
            jumpTo(new monaco.Range(m.startLineNumber, m.startColumn, m.endLineNumber, m.endColumn));
          }}
          insert={
            canInsert && !diffing
              ? {
                  open: pickerOpen,
                  onOpenChange: setPickerOpen,
                  entries,
                  prefer: preferFn,
                  onPick: (e) => {
                    if (!editor) return;
                    const note = insertEntry(editor, e);
                    if (note) toast.info(note);
                  },
                }
              : undefined
          }
          onFormat={!readOnly && !diffing && FORMATTED.has(language) ? () => void editor?.getAction("editor.action.formatDocument")?.run() : undefined}
          onFind={() => {
            setShowDiff(false);
            void editor?.getAction(readOnly ? "actions.find" : "editor.action.startFindReplaceAction")?.run();
          }}
          diff={canDiff ? { active: diffing, onToggle: () => setShowDiff((d) => !d) } : undefined}
        />
      )}
      <div className="relative min-h-0 flex-1">
        <div className={cn("absolute inset-0", diffing && "invisible")} aria-hidden={diffing || undefined}>
          <Editor
            value={value}
            language={language}
            path={path}
            theme={theme === "dark" ? "easyopen5gs-dark" : "easyopen5gs-light"}
            onChange={(v) => onChange?.(v ?? "")}
            onMount={onMount}
            loading={<Spinner />}
            options={{ ...common, ...editing, readOnly }}
          />
        </div>
        {diffing && (
          <div className="absolute inset-0">
            <DiffViewer original={original} modified={value} language={language} path={path} />
          </div>
        )}
      </div>
    </div>
  );
}

let diffViewers = 0;

export function DiffViewer({
  original,
  modified,
  language,
  path,
  sideBySide = true,
}: {
  original: string;
  modified: string;
  language: string;
  /** The file shown; a different one starts at the top again. */
  path?: string;
  /** false shows one unified (inline) column. */
  sideBySide?: boolean;
}) {
  const [theme] = useTheme();
  const editorRef = useRef<monaco.editor.IStandaloneDiffEditor | null>(null);

  // Each viewer owns its two models, under URIs no other viewer uses.
  // @monaco-editor/react creates them on mount and sets their text in place
  // when the content changes. Its own cleanup would dispose them while the
  // editor still shows them, which Monaco reports as "TextModel got disposed
  // before DiffEditorWidget model got reset", so it keeps them
  // (keepCurrent*Model) and this releases them: detached from the editor
  // first, disposed once the editor is gone (see lib/diffmodels.ts). Found by
  // URI, they are released even if the viewer goes before onMount ran.
  const [paths] = useState(() => diffModelPaths(++diffViewers));
  useEffect(
    () => () => {
      const editor = editorRef.current;
      editorRef.current = null;
      const model = (path: string) =>
        monaco.editor.getModel(monaco.Uri.parse(path));
      releaseDiffModels(editor, [model(paths.original), model(paths.modified)]);
    },
    [paths],
  );

  useEffect(() => {
    editorRef.current?.getModifiedEditor().setScrollTop(0);
  }, [path]);

  const onMount: DiffOnMount = (editor) => {
    editorRef.current = editor;
  };

  return (
    <DiffEditor
      original={original}
      modified={modified}
      language={language}
      originalModelPath={paths.original}
      modifiedModelPath={paths.modified}
      keepCurrentOriginalModel
      keepCurrentModifiedModel
      onMount={onMount}
      theme={theme === "dark" ? "easyopen5gs-dark" : "easyopen5gs-light"}
      loading={<Spinner />}
      options={{
        ...common,
        readOnly: true,
        renderSideBySide: sideBySide,
        minimap: { enabled: false },
        hideUnchangedRegions: {
          enabled: true,
          contextLineCount: 3,
          minimumLineCount: 4,
        },
        renderOverviewRuler: true,
      }}
    />
  );
}
