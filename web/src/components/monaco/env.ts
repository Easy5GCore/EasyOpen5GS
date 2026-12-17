// Monaco's web workers, bundled locally (the UI's CSP allows no CDNs).
//
// monaco-editor 0.55 changed editor.createWebWorker: it now takes the worker
// itself (opts.worker) and no longer looks one up by label. monaco-yaml 5.5
// (through monaco-worker-manager 2) still calls it the old way, with
// { moduleId, label, createData }; without a worker Monaco throws inside the
// client and falls back to a main-thread editor worker, which answers every
// YAML request with "Missing requestHandler or method: doValidation" (and
// getFoldingRanges, findLinks…). The wrapper below creates the worker the
// way Monaco's own language services do (esm/vs/common/workers.js): get it
// from MonacoEnvironment.getWorker, post "ignore" (the worker's first
// message starts its initialisation) and then the createData, and hand the
// worker to createWebWorker.
import * as monaco from "monaco-editor";
import EditorWorker from "monaco-editor/esm/vs/editor/editor.worker?worker";
import JsonWorker from "monaco-editor/esm/vs/language/json/json.worker?worker";
import YamlWorker from "./yaml.worker.ts?worker";

self.MonacoEnvironment = {
  getWorker(_id: string, label: string) {
    if (label === "yaml") return new YamlWorker();
    if (label === "json") return new JsonWorker();
    return new EditorWorker();
  },
};

type WorkerOptions = {
  worker?: Worker | Promise<Worker>;
  label?: string;
  moduleId?: string;
  createData?: unknown;
  host?: Record<string, (...args: unknown[]) => unknown>;
  keepIdleModels?: boolean;
};

const api = monaco.editor as unknown as { createWebWorker(opts: WorkerOptions): unknown };
const createWebWorker = api.createWebWorker;

api.createWebWorker = (opts: WorkerOptions) => {
  if (opts.worker) return createWebWorker(opts);
  const worker = Promise.resolve(self.MonacoEnvironment!.getWorker!("workerMain.js", opts.label ?? "monaco-editor-worker")).then((w) => {
    w.postMessage("ignore");
    w.postMessage(opts.createData);
    return w;
  });
  return createWebWorker({ worker, host: opts.host, keepIdleModels: opts.keepIdleModels });
};
