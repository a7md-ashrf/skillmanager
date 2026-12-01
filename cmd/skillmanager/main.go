// Command skillmanager lists and toggles agent skills (SKILL.md) across Claude Code,
// OpenCode, Codex, Cursor and friends.
package main

import (
	"os"

	"skillmanager/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
