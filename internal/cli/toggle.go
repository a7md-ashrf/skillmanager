package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"skillmanager/internal/catalog"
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

// MutationResult is one entry in a JSON mutation response.
type MutationResult struct {
	Skill            string   `json:"skill"`
	Scope            string   `json:"scope"`
	Provider         string   `json:"provider"`
	Source           string   `json:"source"`
	State            string   `json:"state"`
	Origin           string   `json:"origin"`
	StorePath        string   `json:"store_path,omitempty"`
	AffectsAgents    []string `json:"affects_agents"`
	RequiresRestart  bool     `json:"requires_restart"`
	Shared           bool     `json:"shared"`
	SharedAllReaders bool     `json:"shared_all_readers,omitempty"`
	DryRun           bool     `json:"dry_run,omitempty"`
}

// MutationReport is the stable --json contract for off/on.
type MutationReport struct {
	Action  string           `json:"action"`
	DryRun  bool             `json:"dry_run"`
	Results []MutationResult `json:"results"`
	Errors  []string         `json:"errors"`
}

func cmdOff(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("off", flag.ContinueOnError)
	fs.SetOutput(stderr)
	scopeFlag := fs.String("scope", "", "user|project|admin")
	providerFlag := fs.String("provider", "", "only sources owned by this provider")
	agentFlag := fs.String("agent", "", "only sources this agent reads")
	allReaders := fs.Bool("all-readers", false, "acknowledge disabling affects every agent reading the source")
	all := fs.Bool("all", false, "disable every match")
	dryRun := fs.Bool("dry-run", false, "check and report, move nothing")
	jsonOut := fs.Bool("json", false, "machine-readable result")
	if err := parseFlags(fs, args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: skillmanager off <skill-name> [--scope user|project|admin] [--provider id] [--agent id] [--all-readers] [--all] [--dry-run] [--json]")
		return 2
	}
	name := fs.Arg(0)

	scope, scopeErr := parseScope(*scopeFlag)
	if scopeErr != nil {
		if *jsonOut {
			report := MutationReport{Action: "disable", DryRun: *dryRun, Results: []MutationResult{}, Errors: []string{scopeErr.Error()}}
			emitJSON(stdout, report)
		} else {
			fmt.Fprintln(stderr, "skillmanager:", safeErr(scopeErr))
		}
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager: config:", safeErr(err))
	}
	// Toggling acts on real directories, so it always scans instead of trusting
	// a cached snapshot.
	st, err := load(cfg, true)
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager:", safeErr(err))
		return 1
	}

	matches := matchSkills(st.cat.Skills(), name, scope, *providerFlag)
	var enabled []skill.Skill
	for _, m := range matches {
		if m.Enabled {
			enabled = append(enabled, m)
		}
	}

	// Agent selection + honest shared-reader semantics (P1-5).
	agentSel := *agentFlag
	if agentSel != "" {
		var filtered []skill.Skill
		for _, m := range enabled {
			if src, ok := st.cat.SourceByKey(m.SourceKey); ok && catalog.AgentMatches(src, agentSel) {
				filtered = append(filtered, m)
			}
		}
		enabled = filtered
	}

	report := MutationReport{Action: "disable", DryRun: *dryRun, Results: []MutationResult{}, Errors: []string{}}
	fail := func(msg string) int {
		report.Errors = append(report.Errors, msg)
		if *jsonOut {
			emitJSON(stdout, report)
		} else {
			fmt.Fprintln(stderr, "skillmanager:", safe(msg))
		}
		return 1
	}

	switch {
	case len(matches) == 0:
		hints := suggest(st.cat.Skills(), name)
		msg := fmt.Sprintf("no skill named %q", name)
		if len(hints) > 0 {
			msg += "; did you mean: " + strings.Join(hints, ", ")
		}
		return fail(msg)
	case len(enabled) == 0 && len(matches) > 0:
		return fail(fmt.Sprintf("%q has no enabled match in the selected scope", name))
	case len(enabled) > 1 && !*all:
		var b strings.Builder
		fmt.Fprintf(&b, "%q matches %d places — narrow it or pass --all:\n", name, len(enabled))
		for _, m := range enabled {
			fmt.Fprintf(&b, "  %s %s %s\n", m.Scope.Label(), safe(m.Provider), safe(m.Dir))
		}
		return fail(strings.TrimRight(b.String(), "\n"))
	}

	// Shared-directory honesty: refuse a per-agent request that cannot be
	// honored unless explicitly acknowledged.
	if agentSel != "" && !*allReaders {
		for _, m := range enabled {
			if src, ok := st.cat.SourceByKey(m.SourceKey); ok && catalog.Shared(src) {
				readers := catalog.Readers(src)
				return fail(fmt.Sprintf("%q in %s is read by %s; disabling affects all readers, not just %s — pass --all-readers to proceed",
					m.Name, src.Display, strings.Join(readers, ", "), agentSel))
			}
		}
	}

	tg := toggle.New(fsx.New(), st.jrn, cfg.QuarantineRoot())
	for _, m := range enabled {
		src, _ := st.cat.SourceByKey(m.SourceKey)
		readers := catalog.Readers(src)
		res := MutationResult{
			Skill: m.Name, Scope: m.Scope.Label(), Provider: m.Provider,
			Source: src.Path, Origin: m.ItemPath(), AffectsAgents: readers,
			RequiresRestart: true, Shared: catalog.Shared(src),
			SharedAllReaders: agentSel != "" && *allReaders && catalog.Shared(src),
			DryRun:           *dryRun,
		}
		if *dryRun {
			dst, err := tg.CheckDisable(m)
			if err != nil {
				report.Errors = append(report.Errors, m.Name+": "+err.Error())
				continue
			}
			res.State = "would-disable"
			res.StorePath = dst
			report.Results = append(report.Results, res)
			continue
		}
		entry, err := tg.Disable(m)
		if err != nil {
			report.Errors = append(report.Errors, m.Name+": "+err.Error())
			continue
		}
		res.State = "disabled"
		res.StorePath = entry.StorePath
		res.Origin = entry.OriginPath
		report.Results = append(report.Results, res)
	}

	if *jsonOut {
		emitJSON(stdout, report)
	} else {
		for _, r := range report.Results {
			verb := "off"
			if r.DryRun {
				verb = "would off"
			}
			fmt.Fprintf(stdout, "%s  %-8s %-14s %s\n", verb, r.Scope, safe(r.Provider), safe(r.Skill))
			fmt.Fprintf(stdout, "     moved to %s\n", safe(r.StorePath))
			if len(r.AffectsAgents) > 0 {
				fmt.Fprintf(stdout, "     affects %s\n", safeJoin(r.AffectsAgents))
			}
		}
		for _, e := range report.Errors {
			fmt.Fprintln(stderr, "skillmanager:", safe(e))
		}
		if len(report.Results) > 0 && !*dryRun {
			fmt.Fprintln(stdout, "\nMost agents build their skill list at startup: restart the session to apply.")
		}
	}
	if len(report.Errors) > 0 {
		return 1
	}
	return 0
}

func cmdOn(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("on", flag.ContinueOnError)
	fs.SetOutput(stderr)
	scopeFlag := fs.String("scope", "", "user|project|admin")
	providerFlag := fs.String("provider", "", "only sources owned by this provider")
	agentFlag := fs.String("agent", "", "only sources this agent reads")
	allReaders := fs.Bool("all-readers", false, "acknowledge restoring affects every agent reading the source")
	all := fs.Bool("all", false, "enable every match")
	dryRun := fs.Bool("dry-run", false, "check and report, move nothing")
	jsonOut := fs.Bool("json", false, "machine-readable result")
	if err := parseFlags(fs, args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: skillmanager on <skill-name> [--scope ...] [--provider ...] [--agent id] [--all-readers] [--all] [--dry-run] [--json]")
		return 2
	}
	name := fs.Arg(0)

	scope, scopeErr := parseScope(*scopeFlag)
	if scopeErr != nil {
		if *jsonOut {
			report := MutationReport{Action: "enable", DryRun: *dryRun, Results: []MutationResult{}, Errors: []string{scopeErr.Error()}}
			emitJSON(stdout, report)
		} else {
			fmt.Fprintln(stderr, "skillmanager:", safeErr(scopeErr))
		}
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager: config:", safeErr(err))
	}
	st, err := load(cfg, true)
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager:", safeErr(err))
		return 1
	}

	agentSel := *agentFlag
	entries := filterEntries(st.jrn.ByName(name, scope), *providerFlag)
	if agentSel != "" {
		// Restoring is inherently global; an agent filter can only narrow which
		// entries are considered, never make it per-agent.
		var filtered []journal.Entry
		for _, e := range entries {
			if src, ok := st.cat.SourceByKey(e.SourceKey); ok && catalog.AgentMatches(src, agentSel) {
				filtered = append(filtered, e)
			}
		}
		entries = filtered
	}

	report := MutationReport{Action: "enable", DryRun: *dryRun, Results: []MutationResult{}, Errors: []string{}}
	fail := func(msg string) int {
		report.Errors = append(report.Errors, msg)
		if *jsonOut {
			emitJSON(stdout, report)
		} else {
			fmt.Fprintln(stderr, "skillmanager:", safe(msg))
		}
		return 1
	}

	if len(entries) == 0 {
		return fail(fmt.Sprintf("%q is not in quarantine", name))
	}
	if len(entries) > 1 && !*all {
		var b strings.Builder
		fmt.Fprintf(&b, "%q matches %d quarantine entries — pass --all or narrow it:\n", name, len(entries))
		for _, e := range entries {
			fmt.Fprintf(&b, "  %s %s %s %s\n", e.Scope.Label(), safe(e.Provider), e.DisabledAt.Local().Format("2006-01-02 15:04"), safe(e.OriginPath))
		}
		return fail(strings.TrimRight(b.String(), "\n"))
	}
	if agentSel != "" && !*allReaders {
		return fail("restoring is global; per-agent `on` cannot be honored — pass --all-readers to proceed")
	}

	tg := toggle.New(fsx.New(), st.jrn, cfg.QuarantineRoot())
	for _, e := range entries {
		src, _ := st.cat.SourceByKey(e.SourceKey)
		readers := catalog.Readers(src)
		if len(readers) == 0 && e.Provider != "" {
			readers = []string{e.Provider}
		}
		shared := len(readers) > 1
		res := MutationResult{
			Skill: e.SkillName, Scope: e.Scope.Label(), Provider: e.Provider,
			Source: e.SourcePathOf(), Origin: e.OriginPath, StorePath: e.StorePath,
			AffectsAgents: readers, RequiresRestart: true, Shared: shared,
			SharedAllReaders: shared, DryRun: *dryRun,
		}
		if *dryRun {
			if err := tg.CheckEnable(e); err != nil {
				report.Errors = append(report.Errors, e.SkillName+": "+err.Error())
				continue
			}
			res.State = "would-enable"
			report.Results = append(report.Results, res)
			continue
		}
		if err := tg.Enable(e); err != nil {
			report.Errors = append(report.Errors, e.SkillName+": "+err.Error())
			continue
		}
		res.State = "enabled"
		report.Results = append(report.Results, res)
	}

	if *jsonOut {
		emitJSON(stdout, report)
	} else {
		for _, r := range report.Results {
			verb := "on"
			if r.DryRun {
				verb = "would on"
			}
			fmt.Fprintf(stdout, "%s   %-8s %-14s %s\n", verb, r.Scope, safe(r.Provider), safe(r.Skill))
			fmt.Fprintf(stdout, "     restored to %s\n", safe(r.Origin))
			if len(r.AffectsAgents) > 0 {
				fmt.Fprintf(stdout, "     affects %s\n", safeJoin(r.AffectsAgents))
			}
		}
		for _, e := range report.Errors {
			fmt.Fprintln(stderr, "skillmanager:", safe(e))
		}
	}
	if len(report.Errors) > 0 {
		return 1
	}
	return 0
}

func emitJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func cmdRestore(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	all := fs.Bool("all", false, "restore every restorable skill; damaged entries are reported and skipped")
	list := fs.Bool("list", false, "show quarantine contents")
	if err := parseFlags(fs, args); err != nil {
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager: config:", safeErr(err))
	}
	// Toggling acts on real directories, so it always scans instead of trusting
	// a cached snapshot.
	st, err := load(cfg, true)
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager:", safeErr(err))
		return 1
	}

	entries := st.jrn.All()
	if *list || (!*all && fs.NArg() == 0) {
		if len(entries) == 0 {
			fmt.Fprintln(stdout, "quarantine is empty")
			return 0
		}
		w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "SCOPE\tPROVIDER\tSTATE\tSKILL\tDISABLED\tORIGIN")
		for _, e := range entries {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", e.Scope.Label(), safe(e.Provider), e.EffectiveState(), safe(e.SkillName), e.DisabledAt.Local().Format("2006-01-02 15:04"), safe(e.OriginPath))
		}
		w.Flush()
		return 0
	}

	tg := toggle.New(fsx.New(), st.jrn, cfg.QuarantineRoot())
	if *all {
		skippedDamaged := len(st.jrn.Damaged())
		restored, errs := tg.RestoreAll()
		for _, err := range errs {
			fmt.Fprintln(stderr, "skillmanager:", safeErr(err))
		}
		if skippedDamaged > 0 {
			fmt.Fprintf(stdout, "restored %d skill(s), skipped %d damaged\n", restored, skippedDamaged)
		} else {
			fmt.Fprintf(stdout, "restored %d skill(s)\n", restored)
		}
		if len(errs) > 0 {
			return 1
		}
		return 0
	}

	name := fs.Arg(0)
	matches := filterEntries(st.jrn.ByName(name, ""), "")
	if len(matches) == 0 {
		fmt.Fprintf(stderr, "skillmanager: %q is not in quarantine\n", safe(name))
		return 1
	}
	failed := 0
	for _, e := range matches {
		if err := tg.Enable(e); err != nil {
			fmt.Fprintf(stderr, "skillmanager: %s: %v\n", safe(e.SkillName), safeErr(err))
			failed++
			continue
		}
		fmt.Fprintf(stdout, "on   %s\n", safe(e.OriginPath))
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
