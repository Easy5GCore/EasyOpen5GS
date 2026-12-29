package web

import _ "embed"

// NavJSON is the sidebar's definition (src/lib/nav.json): AppShell draws it
// and GET /api/v1/ui/nav serves it, so the two cannot differ.
//
//go:embed src/lib/nav.json
var NavJSON []byte

// SectionsJSON is the page sections (src/lib/sections.json): each page's second vertical navbar draws them and
// GET /api/v1/ui/nav lists them as the page's children, so the two cannot differ.
//
//go:embed src/lib/sections.json
var SectionsJSON []byte
