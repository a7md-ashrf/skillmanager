package cli

import (
	"flag"
	"strings"
)

// parseFlags parses args allowing flags before or after positional arguments
// (Go's flag package stops at the first non-flag; `off alpha --all` must work).
// `--` ends flag parsing. Flags that take a value consume the next token unless
// given as --name=value.
func parseFlags(fs *flag.FlagSet, args []string) error {
	boolFlag := map[string]bool{}
	fs.VisitAll(func(f *flag.Flag) {
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			boolFlag[f.Name] = true
		}
	})
	var flags, pos []string
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if len(a) > 1 && a[0] == '-' {
			name := strings.TrimLeft(a, "-")
			key := name
			hasEq := false
			if idx := strings.Index(name, "="); idx >= 0 {
				key = name[:idx]
				hasEq = true
			}
			flags = append(flags, a)
			if !hasEq && !boolFlag[key] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			i++
			continue
		}
		pos = append(pos, a)
		i++
	}
	return fs.Parse(append(flags, pos...))
}
