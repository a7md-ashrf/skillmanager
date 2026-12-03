package cli

import (
	"strings"

	"skillmanager/internal/sanitize"
)

func safe(s string) string { return sanitize.Line(s) }

func safeErr(err error) string {
	if err == nil {
		return ""
	}
	return sanitize.Line(err.Error())
}

func safeJoin(items []string) string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = sanitize.Line(s)
	}
	return strings.Join(out, ", ")
}
