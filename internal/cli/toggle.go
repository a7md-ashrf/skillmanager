package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"skillmanager/internal/config"
	"skillmanager/internal/fsx"
	"skillmanager/internal/journal"
	"skillmanager/internal/skill"
	"skillmanager/internal/toggle"
)

// matchSkills returns skills whose name matches, honouring scope/provider.
func matchSkills(cat []skill.Skill, name string, scope skill.Scope, provider string) []skill.Skill {
	var out []skill.Skill
	for _, sk := range cat {
		if !strings.EqualFold(sk.Name, name) {
			continue
		}
		if scope != "" && sk.Scope != scope {
			continue
		}
		if provider != "" && !strings.EqualFold(sk.Provider, provider) {
			continue
		}
		out = append(out, sk)
	}
	return out
}

func suggest(cat []skill.Skill, name string) []string {
	var out []string
	needle := strings.ToLower(name)
	for _, sk := range cat {
		if sk.Enabled && strings.Contains(strings.ToLower(sk.Name), needle) {
			out = append(out, fmt.Sprintf("%s (%s, %s)", sk.Name, sk.Scope.Label(), sk.Provider))
		}
	}
	return out
}

func cmdOff(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("off", flag.ContinueOnError)
	fs.SetOutput(stderr)
	scopeFlag := fs.String("scope", "", "user|project|admin")
	providerFlag := fs.String("provider", "", "only this provider")
	all := fs.Bool("all", false, "disable every match")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: skillmanager off <skill-name> [--scope user|project|admin] [--provider id] [--all]")
		return 2
	}
	name := fs.Arg(0)

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager: config:", err)
	}
	// Toggling acts on real directories, so it always scans instead of trusting
	// a cached snapshot.
	st, err := load(cfg, true)
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager:", err)
		return 1
	}

	matches := matchSkills(st.cat.Skills(), name, parseScope(*scopeFlag), *providerFlag)
	var enabled []skill.Skill
	for _, m := range matches {
		if m.Enabled {
			enabled = append(enabled, m)
		}
	}
	switch {
	case len(matches) == 0:
		fmt.Fprintf(stderr, "skillmanager: no skill named %q\n", name)
		if hints := suggest(st.cat.Skills(), name); len(hints) > 0 {
			fmt.Fprintln(stderr, "did you mean:")
			for _, h := range hints {
				fmt.Fprintln(stderr, "  "+h)
			}
		}
		return 1
	case len(enabled) == 0:
		fmt.Fprintf(stderr, "skillmanager: %q is already disabled\n", name)
		return 1
	case len(enabled) > 1 && !*all:
		fmt.Fprintf(stderr, "skillmanager: %q matches %d places — narrow it or pass --all:\n\n", name, len(enabled))
		w := tabwriter.NewWriter(stderr, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "  SCOPE\tPROVIDER\tPATH")
		for _, m := range enabled {
			fmt.Fprintf(w, "  %s\t%s\t%s\n", m.Scope.Label(), m.Provider, m.Dir)
		}
		w.Flush()
		return 1
	}

	tg := toggle.New(fsx.New(), st.jrn, cfg.QuarantineRoot())
	failed := 0
	for _, m := range enabled {
		entry, err := tg.Disable(m)
		if err != nil {
			fmt.Fprintf(stderr, "skillmanager: %s: %v\n", m.Name, err)
			failed++
			continue
		}
		fmt.Fprintf(stdout, "off  %-8s %-14s %s\n", m.Scope.Label(), m.Provider, m.Name)
		fmt.Fprintf(stdout, "     moved to %s\n", entry.StorePath)
	}
	if failed > 0 {
		return 1
	}
	fmt.Fprintln(stdout, "\nMost agents build their skill list at startup: restart the session to apply.")
	return 0
}

func cmdOn(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("on", flag.ContinueOnError)
	fs.SetOutput(stderr)
	scopeFlag := fs.String("scope", "", "user|project|admin")
	providerFlag := fs.String("provider", "", "only this provider")
	all := fs.Bool("all", false, "enable every match")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: skillmanager on <skill-name> [--scope ...] [--provider ...] [--all]")
		return 2
	}
	name := fs.Arg(0)

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager: config:", err)
	}
	// Toggling acts on real directories, so it always scans instead of trusting
	// a cached snapshot.
	st, err := load(cfg, true)
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager:", err)
		return 1
	}

	entries := filterEntries(st.jrn.ByName(name, parseScope(*scopeFlag)), *providerFlag)
	if len(entries) == 0 {
		fmt.Fprintf(stderr, "skillmanager: %q is not in quarantine\n", name)
		return 1
	}
	if len(entries) > 1 && !*all {
		fmt.Fprintf(stderr, "skillmanager: %q matches %d quarantine entries — pass --all or narrow it:\n\n", name, len(entries))
		w := tabwriter.NewWriter(stderr, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "  SCOPE\tPROVIDER\tDISABLED\tPATH")
		for _, e := range entries {
			fmt.Fprintf(w, "  %s\t%s\t%s\t%s\n", e.Scope.Label(), e.Provider, e.DisabledAt.Local().Format("2006-01-02 15:04"), e.OriginPath)
		}
		w.Flush()
		return 1
	}

	tg := toggle.New(fsx.New(), st.jrn, cfg.QuarantineRoot())
	failed := 0
	for _, e := range entries {
		if err := tg.Enable(e); err != nil {
			fmt.Fprintf(stderr, "skillmanager: %s: %v\n", e.SkillName, err)
			failed++
			continue
		}
		fmt.Fprintf(stdout, "on   %-8s %-14s %s\n", e.Scope.Label(), e.Provider, e.SkillName)
		fmt.Fprintf(stdout, "     restored to %s\n", e.OriginPath)
	}
	if failed > 0 {
		return 1
	}
	return 0
}

func cmdRestore(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	all := fs.Bool("all", false, "restore every quarantined skill")
	list := fs.Bool("list", false, "show quarantine contents")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager: config:", err)
	}
	// Toggling acts on real directories, so it always scans instead of trusting
	// a cached snapshot.
	st, err := load(cfg, true)
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager:", err)
		return 1
	}

	entries := st.jrn.All()
	if *list || (!*all && fs.NArg() == 0) {
		if len(entries) == 0 {
			fmt.Fprintln(stdout, "quarantine is empty")
			return 0
		}
		w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "SCOPE\tPROVIDER\tSKILL\tDISABLED\tORIGIN")
		for _, e := range entries {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", e.Scope.Label(), e.Provider, e.SkillName, e.DisabledAt.Local().Format("2006-01-02 15:04"), e.OriginPath)
		}
		w.Flush()
		return 0
	}

	tg := toggle.New(fsx.New(), st.jrn, cfg.QuarantineRoot())
	if *all {
		restored, errs := tg.RestoreAll()
		for _, err := range errs {
			fmt.Fprintln(stderr, "skillmanager:", err)
		}
		fmt.Fprintf(stdout, "restored %d skill(s)\n", restored)
		if len(errs) > 0 {
			return 1
		}
		return 0
	}

	name := fs.Arg(0)
	matches := filterEntries(st.jrn.ByName(name, ""), "")
	if len(matches) == 0 {
		fmt.Fprintf(stderr, "skillmanager: %q is not in quarantine\n", name)
		return 1
	}
	failed := 0
	for _, e := range matches {
		if err := tg.Enable(e); err != nil {
			fmt.Fprintf(stderr, "skillmanager: %s: %v\n", e.SkillName, err)
			failed++
			continue
		}
		fmt.Fprintf(stdout, "on   %s\n", e.OriginPath)
	}
	if failed > 0 {
		return 1
	}
	return 0
}

func filterEntries(entries []journal.Entry, provider string) []journal.Entry {
	if provider == "" {
		return entries
	}
	var out []journal.Entry
	for _, e := range entries {
		if strings.EqualFold(e.Provider, provider) {
			out = append(out, e)
		}
	}
	return out
}
