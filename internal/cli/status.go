package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"skillmanager/internal/catalog"
	"skillmanager/internal/config"
	"skillmanager/internal/fsx"
	"skillmanager/internal/journal"
)

// StatusReport is the stable shape of `skillmanager status --json`.
type StatusReport struct {
	Skill           string   `json:"skill"`
	State           string   `json:"state"` // enabled|disabled|pending|damaged|not-found
	Scope           string   `json:"scope,omitempty"`
	Provider        string   `json:"provider,omitempty"`
	Source          string   `json:"source,omitempty"`
	Dir             string   `json:"dir,omitempty"`
	Entry           string   `json:"entry,omitempty"`
	ItemPath        string   `json:"item_path,omitempty"`
	StorePath       string   `json:"store_path,omitempty"`
	Origin          string   `json:"origin,omitempty"`
	AffectsAgents   []string `json:"affects_agents"`
	Shared          bool     `json:"shared"`
	Fresh           bool     `json:"fresh"`
	Fingerprint     string   `json:"fingerprint,omitempty"`
	RequiresRestart bool     `json:"requires_restart"`
	Detail          string   `json:"detail,omitempty"`
}

func cmdStatus(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	scopeFlag := fs.String("scope", "", "user|project|admin")
	providerFlag := fs.String("provider", "", "only sources owned by this provider")
	agentFlag := fs.String("agent", "", "only sources this agent reads")
	jsonOut := fs.Bool("json", false, "machine-readable result")
	if err := parseFlags(fs, args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: skillmanager status <skill-name> [--scope ...] [--provider ...] [--agent id] [--json]")
		return 2
	}
	name := fs.Arg(0)

	scope, scopeErr := parseScope(*scopeFlag)
	if scopeErr != nil {
		if *jsonOut {
			emitJSON(stdout, StatusReport{Skill: name, State: "not-found", AffectsAgents: []string{}, Fresh: true, Detail: scopeErr.Error()})
		} else {
			fmt.Fprintln(stderr, "skillmanager:", safeErr(scopeErr))
		}
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager: config:", safeErr(err))
	}
	// status is fresh by default; it never silently reports a stale cache.
	st, err := load(cfg, true)
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager:", safeErr(err))
		return 1
	}

	// status is fresh + deep-verified; reconcile cheaply for all entries, then
	// deep-verify only entries that match this skill (pending/restoring always).
	_, _ = st.jrn.RecoverMatchingWith(fsx.New(), journal.VerifyDeep, func(e journal.Entry) bool {
		if !strings.EqualFold(e.SkillName, name) {
			return false
		}
		if scope != "" && e.Scope != scope {
			return false
		}
		if *providerFlag != "" && !strings.EqualFold(e.Provider, *providerFlag) {
			return false
		}
		return true
	})

	var agentFilter func(catalog.Source) bool = func(catalog.Source) bool { return true }
	if *agentFlag != "" {
		agentFilter = func(src catalog.Source) bool { return catalog.AgentMatches(src, *agentFlag) }
	}

	reports := []StatusReport{}
	// Disabled/pending/damaged entries in quarantine for this name.
	entries := st.jrn.ByName(name, scope)
	for _, e := range entries {
		if *providerFlag != "" && !strings.EqualFold(e.Provider, *providerFlag) {
			continue
		}
		src, _ := st.cat.SourceByKey(e.SourceKey)
		if !agentFilter(src) {
			continue
		}
		state := e.EffectiveState()
		detail := ""
		switch state {
		case journal.StatePending:
			detail = "a toggle was interrupted; reconciliation runs on load"
		case journal.StateRestoring:
			detail = "an enable was interrupted; reconciliation runs on load"
		case journal.StateDamaged:
			detail = "inconsistent; see `skillmanager doctor`"
		}
		reports = append(reports, StatusReport{
			Skill: e.SkillName, State: normalizeState(state), Scope: e.Scope.Label(),
			Provider: e.Provider, Source: e.SourcePathOf(), StorePath: e.StorePath,
			Origin: e.OriginPath, AffectsAgents: catalog.Readers(src),
			Shared: catalog.Shared(src), Fresh: true, Fingerprint: e.Fingerprint,
			RequiresRestart: true, Detail: detail,
		})
	}

	// Enabled skills from the fresh scan.
	for _, sk := range matchSkills(st.cat.Skills(), name, scope, *providerFlag) {
		if !sk.Enabled {
			continue
		}
		src, _ := st.cat.SourceByKey(sk.SourceKey)
		if !agentFilter(src) {
			continue
		}
		reports = append(reports, StatusReport{
			Skill: sk.Name, State: "enabled", Scope: sk.Scope.Label(),
			Provider: sk.Provider, Source: src.Path, Dir: sk.Dir, Entry: sk.Entry,
			ItemPath: sk.ItemPath(), AffectsAgents: catalog.Readers(src),
			Shared: catalog.Shared(src), Fresh: true, RequiresRestart: false,
		})
	}

	if len(reports) == 0 {
		rep := StatusReport{Skill: name, State: "not-found", AffectsAgents: []string{}, Fresh: true}
		if *jsonOut {
			emitJSON(stdout, rep)
		} else {
			fmt.Fprintf(stderr, "skillmanager: no skill named %q\n", safe(name))
		}
		return 1
	}

	if *jsonOut {
		if len(reports) == 1 {
			emitJSON(stdout, reports[0])
		} else {
			emitJSON(stdout, reports)
		}
		return 0
	}
	for _, r := range reports {
		fmt.Fprintf(stdout, "%s %s\n", safe(r.Skill), r.State)
		fmt.Fprintf(stdout, "  scope     %s\n", safe(r.Scope))
		fmt.Fprintf(stdout, "  provider  %s\n", safe(r.Provider))
		if r.Source != "" {
			fmt.Fprintf(stdout, "  source    %s\n", safe(r.Source))
		}
		if r.ItemPath != "" {
			fmt.Fprintf(stdout, "  location  %s\n", safe(r.ItemPath))
		}
		if r.StorePath != "" {
			fmt.Fprintf(stdout, "  store     %s\n", safe(r.StorePath))
		}
		if len(r.AffectsAgents) > 0 {
			fmt.Fprintf(stdout, "  read by   %s\n", safeJoin(r.AffectsAgents))
		}
		if r.Shared {
			fmt.Fprintln(stdout, "  shared    disabling affects every reader")
		}
		if r.Detail != "" {
			fmt.Fprintf(stdout, "  note      %s\n", safe(r.Detail))
		}
	}
	return 0
}

func normalizeState(s string) string {
	switch s {
	case journal.StatePending, journal.StateRestoring:
		return s
	case journal.StateDamaged:
		return "damaged"
	default:
		return "disabled"
	}
}
