package cfgformat

import (
	"strconv"
	"strings"
)

// Shared line helpers of the line-oriented formats (INI, env, Redis).

func classifyValue(raw string) (string, string) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", TypeFlag
	}
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return v[1 : len(v)-1], TypeString
	}
	if _, err := strconv.ParseInt(v, 0, 64); err == nil {
		return v, TypeInt
	}
	switch strings.ToLower(v) {
	case "yes", "no", "on", "off", "true", "false":
		return v, TypeBool
	}
	return v, TypeRaw
}

func leadingSpace(l string) string {
	return l[:len(l)-len(strings.TrimLeft(l, " \t"))]
}
