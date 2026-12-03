// Package sanitize removes terminal control sequences from untrusted strings
// (skill names, descriptions, paths, symlink targets, warnings, preview bodies)
// before they are rendered, so a shared skill cannot emit raw ESC bytes, spoof
// UI, or manipulate the terminal (e.g. clear-screen, OSC 52 clipboard).
package sanitize

import "strings"

// Line returns s with all ANSI escape sequences and C0/C1 control characters
// removed, and every run of whitespace (including newlines) collapsed to a
// single space, trimmed. Use for single-line fields: names, descriptions,
// paths, warnings.
func Line(s string) string {
	s = strip(s, false)
	fields := strings.Fields(s)
	return strings.Join(fields, " ")
}

// Text returns s with ANSI escape sequences and C0/C1 control characters
// removed, preserving newlines and tabs, and \r\n/\r normalized to \n. Use for
// multi-line bodies such as a rendered preview.
func Text(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strip(s, true)
}

func strip(s string, keepWS bool) string {
	runes := []rune(s)
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(runes) {
		r := runes[i]
		switch {
		case r == 0x1B: // ESC
			i = skipEscape(runes, i+1)
		case r >= 0x80 && r <= 0x9F: // 8-bit C1 controls
			switch r {
			case 0x9B: // CSI
				i = skipCSI(runes, i+1)
			case 0x90, 0x98, 0x9D, 0x9E, 0x9F: // DCS SOS OSC PM APC
				i = skipString(runes, i+1)
			default:
				i++
			}
		case r < 0x20 || r == 0x7F: // C0 + DEL
			switch {
			case keepWS && (r == '\n' || r == '\t'):
				b.WriteRune(r)
			case !keepWS && (r == '\n' || r == '\r' || r == '\t'):
				b.WriteByte(' ') // becomes a field separator
			}
			i++
		default:
			b.WriteRune(r)
			i++
		}
	}
	return b.String()
}

// skipEscape skips one ESC-introduced sequence starting just after ESC.
func skipEscape(r []rune, i int) int {
	if i >= len(r) {
		return len(r)
	}
	c := r[i]
	switch {
	case c == '[': // CSI
		return skipCSI(r, i+1)
	case c == ']': // OSC
		return skipString(r, i+1)
	case c == 'P', c == 'X', c == '^', c == '_': // DCS SOS PM APC
		return skipString(r, i+1)
	case c == '(', c == ')', c == '*', c == '+', c == '#': // charset / mode designators
		return i + 2
	case c == 0x1B: // ESC ESC: drop first, reprocess
		return i
	default: // single-byte Fe escape
		return i + 1
	}
}

// skipCSI skips a CSI sequence up to and including its final byte (0x40-0x7E).
func skipCSI(r []rune, i int) int {
	for i < len(r) {
		c := r[i]
		i++
		if c >= 0x40 && c <= 0x7E {
			return i
		}
	}
	return len(r)
}

// skipString skips a string-terminated sequence (OSC/DCS/...) up to and
// including BEL, ST (ESC \), or 8-bit ST (0x9C).
func skipString(r []rune, i int) int {
	for i < len(r) {
		c := r[i]
		if c == 0x07 || c == 0x9C { // BEL / ST
			return i + 1
		}
		if c == 0x1B { // possible ST: ESC backslash
			if i+1 < len(r) && r[i+1] == '\\' {
				return i + 2
			}
			return i + 1
		}
		i++
	}
	return len(r)
}
