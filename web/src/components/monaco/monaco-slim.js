// Vite aliases the bare "monaco-editor" import to this module so the bundle
// carries only the editor core and the languages EasyOpen5GS edits (the full
// entry adds TypeScript, HTML and CSS services and ~60 grammars). YAML's
// grammar colours a file before monaco-yaml's worker answers.
export * from 'monaco-editor/esm/vs/editor/edcore.main.js'
import 'monaco-editor/esm/vs/basic-languages/yaml/yaml.contribution.js'
import 'monaco-editor/esm/vs/basic-languages/xml/xml.contribution.js'
import 'monaco-editor/esm/vs/basic-languages/shell/shell.contribution.js'
import 'monaco-editor/esm/vs/basic-languages/python/python.contribution.js'
import 'monaco-editor/esm/vs/basic-languages/sql/sql.contribution.js'
import 'monaco-editor/esm/vs/language/json/monaco.contribution.js'
