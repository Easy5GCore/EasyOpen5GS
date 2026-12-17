// Entry of the YAML language worker. It only re-exports monaco-yaml's
// worker, but as an import from our own source: Vite's dev server then
// pre-bundles monaco-yaml's worker like any other dependency, which turns
// its one CommonJS dependency (path-browserify) into ESM. Loaded directly
// (monaco-yaml/yaml.worker?worker) the dev server serves path-browserify
// raw, the worker dies on "module is not defined" and Monaco falls back to
// the main-thread editor worker ("Missing requestHandler…"). Builds bundle
// either way; this keeps dev and production the same.
import "monaco-yaml/yaml.worker.js";
