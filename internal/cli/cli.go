// Package cli is the command surface of skillmanager. It owns argument parsing and
// text output; all real work lives in the packages it calls.
package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"skillmanager/internal/app"
	"skillmanager/internal/cache"
	"skillmanager/internal/catalog"
	"skillmanager/internal/config"
	"skillmanager/internal/icons"
	"skillmanager/internal/journal"
	"skillmanager/internal/skill"
	"skillmanager/internal/xdg"
)

// Version is the tool version.
const Version = "0.1.0-dev"

const usage = `skillmanager — see and switch agent skills on or off

Usage:
  skillmanager                     interactive TUI
  skillmanager list [flags]        list skills (human or --json)
  skillmanager off <name>          disable a skill (moves it to quarantine)
  skillmanager on <name>           re-enable a skill
  skillmanager restore --all       restore everything from quarantine
  skillmanager scan                refresh and summarise discovery
  skillmanager doctor              diagnose paths, agents and permissions
  skillmanager glyphs              print the icon table (font check)
  skillmanager version

List flags:
  --json              machine-readable catalog
  --scope user|project|admin|all
  --provider <id>     only sources owned by this provider
  --agent <id>        only sources this agent reads
  --off               only disabled skills
  --icons auto|nerd|ascii|none
  --refresh           ignore the scan cache

Scan flags:
  --json              stats as JSON
  --cached            read the cache instead of scanning

Scans are cached for 9h (config: cache_ttl). The TUI's r key and --refresh
replace the cache with a fresh walk of the filesystem.
`

// Run executes a command and returns the process exit code.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "list", "ls":
			return cmdList(args[1:], stdout, stderr)
		case "off", "disable":
			return cmdOff(args[1:], stdout, stderr)
		case "on", "enable":
			return cmdOn(args[1:], stdout, stderr)
		case "restore":
			return cmdRestore(args[1:], stdout, stderr)
		case "scan":
			return cmdScan(args[1:], stdout, stderr)
		case "doctor":
			return cmdDoctor(args[1:], stdout, stderr)
		case "glyphs", "icons":
			return cmdGlyphs(args[1:], stdout, stderr)
		case "version", "--version", "-v":
			fmt.Fprintln(stdout, "skillmanager "+Version)
			return 0
		case "help", "--help", "-h":
			fmt.Fprint(stdout, usage)
			return 0
		case "tui":
			return cmdTUI(stdin, stdout, stderr)
		default:
			fmt.Fprintf(stderr, "skillmanager: unknown command %q\n\n%s", args[0], usage)
			return 2
		}
	}
	return cmdTUI(stdin, stdout, stderr)
}

type state struct {
	cfg   config.Config
	cat   catalog.Catalog
	jrn   *journal.Store
	icons icons.Set
}

// load discovers everything and attaches the quarantine journal. With fresh
// set, the scan cache is ignored and rewritten.
func load(cfg config.Config, fresh bool) (state, error) {
	loadFn := app.Load
	if fresh {
		loadFn = app.LoadFresh
	}
	a, err := loadFn(cfg)
	if err != nil {
		return state{}, err
	}
	return state{cfg: cfg, cat: a.Cat, jrn: a.Journal, icons: a.Icons}, nil
}

func cmdList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "machine-readable catalog")
	scopeFlag := fs.String("scope", "all", "user|project|admin|all")
	providerFlag := fs.String("provider", "", "only this provider id")
	agentFlag := fs.String("agent", "", "only sources this agent reads")
	offOnly := fs.Bool("off", false, "only disabled skills")
	iconsFlag := fs.String("icons", "", "auto|nerd|ascii|none")
	refresh := fs.Bool("refresh", false, "ignore the scan cache")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager: config:", err)
	}
	if *iconsFlag != "" {
		cfg.Icons = *iconsFlag
	}
	st, err := load(cfg, *refresh)
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager:", err)
		return 1
	}

	cat := st.cat.Filter(parseScope(*scopeFlag), *providerFlag, *agentFlag, *offOnly)

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(cat); err != nil {
			fmt.Fprintln(stderr, "skillmanager:", err)
			return 1
		}
		return 0
	}

	ic := st.icons
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "\tSTATE\tSCOPE\tPROVIDER\tSKILL\tDESCRIPTION\tAGENTS")
	rows := 0
	for _, src := range cat.Sources {
		if len(src.Skills) == 0 {
			continue
		}
		for _, sk := range src.Skills {
			rows++
			mark := ""
			if src.ReadOnly {
				mark = ic.Get("lock")
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				mark,
				ic.Status(sk.Enabled),
				sk.Scope.Label(),
				src.ProviderName,
				sk.Name,
				truncate(sk.Description, 44),
				strings.Join(src.Agents, ", "),
			)
		}
	}
	w.Flush()
	if rows == 0 {
		fmt.Fprintln(stdout, "no skills found")
	}
	fmt.Fprintf(stdout, "\n%d skills in %d sources · %d on · %d off · %s\n",
		cat.Stats.Skills, cat.Stats.Sources, cat.Stats.Enabled, cat.Stats.Disabled, scanLabel(cat))
	printWarnings(stdout, cat.Warnings)
	return 0
}

func cmdScan(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print stats as JSON")
	cached := fs.Bool("cached", false, "read the scan cache instead of scanning")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager: config:", err)
	}
	st, err := load(cfg, !*cached)
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager:", err)
		return 1
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(st.cat.Stats)
		return 0
	}
	fmt.Fprintf(stdout, "home       %s\n", st.cat.Home)
	fmt.Fprintf(stdout, "config     %s\n", displayConfigPath(cfg))
	fmt.Fprintf(stdout, "sources    %d\n", st.cat.Stats.Sources)
	fmt.Fprintf(stdout, "projects   %d\n", st.cat.Stats.Projects)
	fmt.Fprintf(stdout, "skills     %d (%d on, %d off)\n", st.cat.Stats.Skills, st.cat.Stats.Enabled, st.cat.Stats.Disabled)
	fmt.Fprintf(stdout, "agents     %s\n", strings.Join(st.cat.Stats.Agents, ", "))
	fmt.Fprintf(stdout, "took       %dms\n", st.cat.DurationMS)
	fmt.Fprintf(stdout, "cache      %s (ttl %s)\n", cacheState(st.cat), cfg.CacheTTL)
	printWarnings(stdout, st.cat.Warnings)
	return 0
}

func cmdDoctor(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	refresh := fs.Bool("refresh", false, "ignore the scan cache")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager: config:", err)
	}
	st, err := load(cfg, *refresh)
	if err != nil {
		fmt.Fprintln(stderr, "skillmanager:", err)
		return 1
	}
	ic := st.icons

	fmt.Fprintf(stdout, "home        %s\n", st.cat.Home)
	fmt.Fprintf(stdout, "config      %s\n", displayConfigPath(cfg))
	fmt.Fprintf(stdout, "journal     %s (%d entries)\n", cfg.JournalPath(), len(st.cat.Disabled))
	fmt.Fprintf(stdout, "quarantine  %s\n", cfg.QuarantineRoot())
	fmt.Fprintf(stdout, "cache       %s (%s)\n", cache.Path(), cacheState(st.cat))
	fmt.Fprintf(stdout, "agents      %s\n", strings.Join(st.cat.Stats.Agents, ", "))
	fmt.Fprintf(stdout, "projects    %d\n\n", st.cat.Stats.Projects)

	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "\tSOURCE\tSCOPE\tPROVIDER\tSKILLS\tREAD BY")
	for _, src := range st.cat.Sources {
		flags := ""
		if src.ReadOnly {
			flags += ic.Get("lock")
		}
		if src.Unclaimed {
			flags += ic.Get("unclaimed")
		}
		if src.Err != "" {
			flags += ic.Get("warn")
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\n",
			flags, src.Display, src.Scope.Label(), src.ProviderName, len(src.Skills), strings.Join(src.Agents, ", "))
	}
	w.Flush()

	if len(st.cat.Projects) > 0 {
		fmt.Fprintln(stdout, "\nprojects")
		for _, p := range st.cat.Projects {
			label := p.Language
			if p.Framework != "" {
				label = p.Framework
			}
			if label == "" {
				label = "unknown"
			}
			fmt.Fprintf(stdout, "  %s %s  (%s)\n", ic.Get(p.Icon), p.Display, label)
		}
	}

	var broken []skill.Skill
	for _, sk := range st.cat.Skills() {
		for _, warn := range sk.Warnings {
			if strings.Contains(warn, "unreadable") || strings.Contains(warn, "parse") {
				broken = append(broken, sk)
				break
			}
		}
	}
	if len(broken) > 0 {
		fmt.Fprintln(stdout, "\nunreadable skills")
		for _, sk := range broken {
			fmt.Fprintf(stdout, "  %s %s: %s\n", ic.Get("warn"), sk.Name, strings.Join(sk.Warnings, "; "))
		}
	}

	printWarnings(stdout, st.cat.Warnings)
	return 0
}

func cmdGlyphs(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("glyphs", flag.ContinueOnError)
	fs.SetOutput(stderr)
	mode := fs.String("icons", "", "auto|nerd|ascii|none")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *mode == "" {
		if cfg, err := config.Load(); err == nil {
			*mode = cfg.Icons
		}
	}
	set := icons.New(*mode)
	fmt.Fprintf(stdout, "icons mode: %s\n\n", set.Mode())

	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "KEY\tNAME\tGLYPH\tCODEPOINT\tASCII")
	for _, d := range icons.Definitions() {
		r, _ := utf8.DecodeRuneInString(d.Nerd)
		cp := "-"
		if r != utf8.RuneError {
			cp = fmt.Sprintf("U+%04X", r)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", d.Key, d.Name, set.Get(d.Key), cp, d.ASCII)
	}
	w.Flush()
	fmt.Fprintln(stdout, "\nIf a glyph renders as a box, your font lacks it: use --icons ascii.")
	return 0
}

func parseScope(s string) skill.Scope {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "user":
		return skill.ScopeUser
	case "project":
		return skill.ScopeProject
	case "admin":
		return skill.ScopeAdmin
	default:
		return ""
	}
}

func displayConfigPath(cfg config.Config) string {
	if cfg.Path == "" {
		return "(defaults)"
	}
	return xdg.Collapse(xdg.Home(), cfg.Path)
}

func printWarnings(w io.Writer, warnings []string) {
	if len(warnings) == 0 {
		return
	}
	fmt.Fprintln(w, "\nwarnings")
	for _, warn := range warnings {
		fmt.Fprintln(w, "  - "+warn)
	}
}

// scanLabel is the timing shown in list and scan output: milliseconds for a
// live walk, or how long ago the cached one ran.
func scanLabel(cat catalog.Catalog) string {
	if cat.Cached {
		return "cached, scanned " + ageShort(cat.ScannedAt)
	}
	return fmt.Sprintf("%dms", cat.DurationMS)
}

func cacheState(cat catalog.Catalog) string {
	if cat.Cached {
		return "hit, scanned " + ageShort(cat.ScannedAt)
	}
	return "fresh walk stored"
}

func ageShort(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	default:
		return fmt.Sprintf("%d hours ago", int(d.Hours()))
	}
}

func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}
