// Monaco is bundled locally (the UI's CSP allows no CDNs). This module wires
// the workers (env.ts), YAML (yaml.ts), the grammars of the other languages
// EasyOpen5GS edits (languages.ts), the EasyOpen5GS themes (themes.ts) and
// the catalog-driven completion, hover and outline (intel.ts). Import it
// once before rendering an editor.
import "./env";
import * as monaco from "monaco-editor";
import { loader } from "@monaco-editor/react";
import "./yaml";
import "./languages";
import "./themes";
import "./intel";

loader.config({ monaco });

export { setYamlSchema } from "./yaml";
export { bindCatalog, breadcrumbAt, fitsCursor, insertEntry, insertableEntries, type Crumb, type EditorCatalog } from "./intel";

/** Highlights «secret:NAME» placeholders as locked tokens. */
export function decorateSecrets(editor: monaco.editor.ICodeEditor) {
  const model = editor.getModel();
  if (!model) return () => {};
  let ids: string[] = [];
  const update = () => {
    const matches = model.findMatches("«secret:[A-Za-z0-9_.\\-]+»", false, true, false, null, false);
    ids = model.deltaDecorations(
      ids,
      matches.map((m) => ({
        range: m.range,
        options: {
          inlineClassName: "eims-secret",
          hoverMessage: {
            value:
              "Stored secret — the real value is kept encrypted and inserted only when the file is written. Change it under **Administration → Secrets**.",
          },
        },
      })),
    );
  };
  update();
  const sub = model.onDidChangeContent(update);
  return () => {
    sub.dispose();
    if (!model.isDisposed()) model.deltaDecorations(ids, []);
  };
}

export { monaco };
