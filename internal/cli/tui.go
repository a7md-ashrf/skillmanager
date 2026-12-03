package cli

import (
	"fmt"
	"io"

	"skillmanager/internal/app"
	"skillmanager/internal/config"
	"skillmanager/internal/tui"
)

// cmdTUI runs the interactive interface.
func cmdTUI(stdin io.Reader, stdout, stderr io.Writer) int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager: config:", safeErr(err))
	}
	a, err := app.Load(cfg)
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager:", safeErr(err))
		return 1
	}
	if err := tui.Run(a); err != nil {
		fmt.Fprintln(stderr, "skillmanager:", safeErr(err))
		return 1
	}
	return 0
}
