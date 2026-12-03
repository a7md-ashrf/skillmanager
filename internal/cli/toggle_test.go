package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sandbox(t *testing.T, skillName string, sharedDir string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Chdir(home)
	dir := filepath.Join(home, sharedDir, skillName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + skillName + "\ndescription: does things\n---\n# " + skillName + "\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

func runCLI(args ...string) (code int, out, errs string) {
	var stdout, stderr bytes.Buffer
	code = Run(args, strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestOffRefusesSharedSourceWithoutAllReaders(t *testing.T) {
	sandbox(t, "alpha", ".claude/skills")
	code, _, errs := runCLI("off", "alpha", "--agent", "cursor")
	if code != 1 {
		t.Fatalf("code=%d", code)
	}
	if !strings.Contains(errs, "--all-readers") {
		t.Fatalf("no reader list / refusal: %s", errs)
	}
	if !strings.Contains(errs, "claude-code") {
		t.Fatalf("full reader list not printed: %s", errs)
	}
}

func TestOffAgentOnSharedSourceWithAllReaders(t *testing.T) {
	sandbox(t, "alpha", ".claude/skills")
	code, out, _ := runCLI("off", "alpha", "--agent", "cursor", "--all-readers")
	if code != 0 {
		t.Fatalf("code=%d out=%s", code, out)
	}
	if !strings.Contains(out, "affects") {
		t.Fatalf("affected agents not shown: %s", out)
	}
}

func TestOffJsonMutationResult(t *testing.T) {
	sandbox(t, "alpha", ".claude/skills")
	code, out, _ := runCLI("off", "alpha", "--json")
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	var rep MutationReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if rep.Action != "disable" || len(rep.Results) != 1 {
		t.Fatalf("report=%+v", rep)
	}
	r := rep.Results[0]
	if r.Skill != "alpha" || r.State != "disabled" || !r.RequiresRestart || r.StorePath == "" || len(r.AffectsAgents) == 0 {
		t.Fatalf("result=%+v", r)
	}
	if len(rep.Errors) != 0 {
		t.Fatalf("errors=%v", rep.Errors)
	}
	// restore json
	code, out, _ = runCLI("on", "alpha", "--json")
	if code != 0 {
		t.Fatalf("on code=%d", code)
	}
	var rep2 MutationReport
	_ = json.Unmarshal([]byte(out), &rep2)
	if rep2.Action != "enable" || len(rep2.Results) != 1 || rep2.Results[0].State != "enabled" {
		t.Fatalf("on report=%+v", rep2)
	}
}

func TestOffDryRunMovesNothing(t *testing.T) {
	home := sandbox(t, "alpha", ".claude/skills")
	dir := filepath.Join(home, ".claude", "skills", "alpha")
	code, out, _ := runCLI("off", "alpha", "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	if !strings.Contains(out, "would-disable") {
		t.Fatalf("not a dry-run result: %s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err != nil {
		t.Fatal("dry-run moved the skill!")
	}
	// journal untouched
	if _, err := os.Stat(filepath.Join(home, ".local", "state", "skillmanager", "journal.json")); err == nil {
		data, _ := os.ReadFile(filepath.Join(home, ".local", "state", "skillmanager", "journal.json"))
		if strings.Contains(string(data), "alpha") {
			t.Fatal("dry-run wrote the journal")
		}
	}
}

func TestStatusJson(t *testing.T) {
	sandbox(t, "alpha", ".claude/skills")
	code, out, _ := runCLI("status", "alpha", "--json")
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	var rep StatusReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if rep.State != "enabled" || rep.Skill != "alpha" || !rep.Fresh || len(rep.AffectsAgents) == 0 {
		t.Fatalf("status=%+v", rep)
	}
	// disable then status
	if code, _, _ := runCLI("off", "alpha"); code != 0 {
		t.Fatal("off failed")
	}
	code, out, _ = runCLI("status", "alpha", "--json")
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	var rep2 StatusReport
	_ = json.Unmarshal([]byte(out), &rep2)
	if rep2.State != "disabled" || rep2.StorePath == "" {
		t.Fatalf("disabled status=%+v", rep2)
	}
}

func TestDoctorJson(t *testing.T) {
	sandbox(t, "alpha", ".claude/skills")
	code, out, _ := runCLI("doctor", "--json")
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	var rep map[string]any
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if rep["journal_path"] == nil || rep["journal_version"] == nil {
		t.Fatalf("journal info missing: %+v", rep)
	}
}

func TestStableExitCodes(t *testing.T) {
	sandbox(t, "alpha", ".claude/skills")
	if code, _, _ := runCLI("off", "nope"); code != 1 {
		t.Fatalf("not-found code=%d", code)
	}
	if code, _, _ := runCLI("off"); code != 2 {
		t.Fatalf("usage code=%d", code)
	}
	if code, _, _ := runCLI("bogus"); code != 2 {
		t.Fatalf("unknown command code=%d", code)
	}
}

func TestRelativeQuarantineRootIsNotCwdDependent(t *testing.T) {
	home := sandbox(t, "alpha", ".claude/skills")
	configDir := filepath.Join(home, ".config", "skillmanager")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.toml"), []byte("quarantine = \"relq\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	workA := filepath.Join(home, "workA")
	workB := filepath.Join(home, "workB")
	if err := os.MkdirAll(workA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workB, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Chdir(workA)
	if code, _, errs := runCLI("off", "alpha"); code != 0 {
		t.Fatalf("off failed code=%d err=%s", code, errs)
	}
	if _, err := os.Stat(filepath.Join(configDir, "relq", "user", "claude-code")); err != nil {
		t.Fatalf("relative quarantine not resolved against config dir: %v", err)
	}

	t.Chdir(workB)
	if code, _, errs := runCLI("on", "alpha"); code != 0 {
		t.Fatalf("on from another cwd failed code=%d err=%s", code, errs)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "alpha", "SKILL.md")); err != nil {
		t.Fatalf("skill not restored: %v", err)
	}
}

func TestOnAndStatusMatchCaseInsensitivelyLikeOff(t *testing.T) {
	home := sandbox(t, "alpha", ".claude/skills")
	skillPath := filepath.Join(home, ".claude", "skills", "alpha", "SKILL.md")
	if code, _, errs := runCLI("off", "ALPHA"); code != 0 {
		t.Fatalf("off failed code=%d err=%s", code, errs)
	}
	if code, _, errs := runCLI("on", "aLpHa"); code != 0 {
		t.Fatalf("on mixed-case failed code=%d err=%s", code, errs)
	}
	if _, err := os.Stat(skillPath); err != nil {
		t.Fatalf("mixed-case on did not restore: %v", err)
	}
	// Disable again, then status with a different case.
	if code, _, errs := runCLI("off", "alpha"); code != 0 {
		t.Fatalf("off again failed code=%d err=%s", code, errs)
	}
	if code, _, errs := runCLI("status", "ALPHA"); code != 0 {
		t.Fatalf("status mixed-case failed code=%d err=%s", code, errs)
	}
}

func TestInvalidScopeIsRejectedBeforeMutation(t *testing.T) {
	home := sandbox(t, "alpha", ".claude/skills")
	skillPath := filepath.Join(home, ".claude", "skills", "alpha", "SKILL.md")
	if code, _, errs := runCLI("off", "alpha", "--scope", "bogus"); code != 2 {
		t.Fatalf("off invalid scope code=%d err=%s", code, errs)
	}
	if _, err := os.Stat(skillPath); err != nil {
		t.Fatalf("invalid scope moved source: %v", err)
	}
	if code, _, errs := runCLI("list", "--scope", "bogus"); code != 2 {
		t.Fatalf("list invalid scope code=%d err=%s", code, errs)
	}
	if code, _, errs := runCLI("status", "alpha", "--scope", "bogus"); code != 2 {
		t.Fatalf("status invalid scope code=%d err=%s", code, errs)
	}
	if code, _, errs := runCLI("list", "--scope", "all"); code != 0 {
		t.Fatalf("list scope all should work code=%d err=%s", code, errs)
	}
}

func TestTextOutputStripsTerminalControlSequences(t *testing.T) {
	name := "\x1b[2Jpwned\x1b]52;c;Zm9v\x07"
	home := sandbox(t, name, ".claude/skills")
	_ = home
	if code, out, errs := runCLI("off", name); code != 0 {
		t.Fatalf("off hostile name failed code=%d err=%q", code, errs)
	} else if strings.Contains(out, "\x1b") || strings.Contains(out, "\x07") || strings.Contains(errs, "\x1b") || strings.Contains(errs, "\x07") {
		t.Fatalf("off leaked control bytes out=%q err=%q", out, errs)
	}
	if code, out, errs := runCLI("status", name); code != 0 {
		t.Fatalf("status hostile name failed code=%d err=%q", code, errs)
	} else if strings.Contains(out, "\x1b") || strings.Contains(out, "\x07") || strings.Contains(errs, "\x1b") || strings.Contains(errs, "\x07") {
		t.Fatalf("status leaked control bytes out=%q err=%q", out, errs)
	}
	if code, out, errs := runCLI("restore", "--list"); code != 0 {
		t.Fatalf("restore list failed code=%d err=%q", code, errs)
	} else if strings.Contains(out, "\x1b") || strings.Contains(out, "\x07") || strings.Contains(errs, "\x1b") || strings.Contains(errs, "\x07") {
		t.Fatalf("restore leaked control bytes out=%q err=%q", out, errs)
	}
	// JSON is truthful and escapes controls; it must not emit raw ESC/BEL.
	if code, out, _ := runCLI("status", name, "--json"); code != 0 {
		t.Fatalf("json status failed code=%d", code)
	} else if strings.Contains(out, "\x1b") || strings.Contains(out, "\x07") {
		t.Fatalf("json leaked raw control bytes %q", out)
	}
}
