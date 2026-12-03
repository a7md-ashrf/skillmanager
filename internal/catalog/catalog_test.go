package catalog

import (
	"path/filepath"
	"testing"

	"skillmanager/internal/journal"
)

func TestDisabledFileSkillHasValidPaths(t *testing.T) {
	e := journal.Entry{
		ID: "x", SkillName: "loose", Kind: "file",
		SourceKey: "user:/h/.claude/skills", OriginPath: "/h/.claude/skills/loose.md",
		StorePath: "/q/loose.md", Description: "a loose file skill", State: journal.StateDisabled,
	}
	sk := SkillFromEntry(e)
	if !sk.IsFile {
		t.Fatal("file-form not marked")
	}
	if sk.Dir != "/h/.claude/skills" {
		t.Fatalf("dir=%s", sk.Dir)
	}
	if sk.Entry != "/h/.claude/skills/loose.md" {
		t.Fatalf("entry=%s (no synthesized SKILL.md inside a file)", sk.Entry)
	}
	if sk.ItemPath() != e.OriginPath {
		t.Fatalf("item=%s", sk.ItemPath())
	}
	if sk.Description != "a loose file skill" {
		t.Fatalf("description lost: %q", sk.Description)
	}
	if sk.Disabled == nil || sk.Disabled.State != journal.StateDisabled {
		t.Fatalf("state lost: %+v", sk.Disabled)
	}
}

func TestDisabledDirSkillEntry(t *testing.T) {
	e := journal.Entry{ID: "x", SkillName: "a", Kind: "dir", OriginPath: "/h/.claude/skills/a", StorePath: "/q/a"}
	sk := SkillFromEntry(e)
	if sk.Entry != filepath.Join(e.OriginPath, "SKILL.md") {
		t.Fatalf("entry=%s", sk.Entry)
	}
	if sk.Dir != e.OriginPath {
		t.Fatalf("dir=%s", sk.Dir)
	}
}

func TestOrphanSourceUsesSourcePath(t *testing.T) {
	c := Catalog{Home: "/h"}
	e := journal.Entry{
		ID: "x", SkillName: "loose", Kind: "dir",
		SourceKey:  "user:/h/misc/loose", // standalone source == skill dir
		OriginPath: "/h/misc/loose", StorePath: "/q/loose", Provider: "unclaimed",
	}
	c.Finalize([]journal.Entry{e})
	if len(c.Sources) != 1 {
		t.Fatalf("sources=%d", len(c.Sources))
	}
	if c.Sources[0].Path != "/h/misc/loose" {
		t.Fatalf("orphan source path=%s want /h/misc/loose", c.Sources[0].Path)
	}
}

func TestAgentMatchingSharedHelper(t *testing.T) {
	s := Source{Provider: "claude-code", Agents: []string{"claude-code", "opencode", "cursor"}}
	if !AgentMatches(s, "CURSOR") {
		t.Fatal("agent match case-insensitive failed")
	}
	if AgentMatches(s, "codex") {
		t.Fatal("non-reader matched")
	}
	if !Shared(s) {
		t.Fatal("shared not detected")
	}
	if Shared(Source{Agents: []string{"cursor"}}) {
		t.Fatal("exclusive source marked shared")
	}
	if got := Readers(Source{Provider: "p"}); len(got) != 1 || got[0] != "p" {
		t.Fatalf("owner-implies-reader: %v", got)
	}
}
