package web

import _ "embed"

// NavJSON is the sidebar's definition (src/lib/nav.json): AppShell draws it
// and GET /api/v1/ui/nav serves it, so the two cannot differ.
//
//go:embed src/lib/nav.json
var NavJSON []byte
