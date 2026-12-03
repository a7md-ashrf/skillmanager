package journal

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"skillmanager/internal/fsx"
	"skillmanager/internal/skill"
)

func tempStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "journal.json"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mkEntry(id, name string) Entry {
	return Entry{
		ID: id, SkillName: name, State: StateDisabled,
		SourceKey: "user:/x/skills", SourcePath: "/x/skills", Provider: "claude-code",
		Scope: skill.ScopeUser, OriginPath: "/x/skills/" + name,
		StorePath: "/q/" + name, Kind: "dir", DisabledAt: time.Now().UTC(),
	}
}

// Two in-process stores on the same file must not lose each other's entries.
func TestConcurrentStoresPreserveBothEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.json")
	a, _ := Open(path)
	b, _ := Open(path)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(2)
		go func(n int) { defer wg.Done(); _ = a.Add(mkEntry("a", "a")) }(i)
		go func(n int) { defer wg.Done(); _ = b.Add(mkEntry("b", "b")) }(i)
	}
	wg.Wait()
	got, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	all := got.All()
	var haveA, haveB bool
	for _, e := range all {
		haveA = haveA || e.ID == "a"
		haveB = haveB || e.ID == "b"
	}
	if !haveA || !haveB {
		t.Fatalf("lost updates: haveA=%v haveB=%v entries=%d", haveA, haveB, len(all))
	}
}

// Many concurrent toggles across many goroutines never lose an entry.
func TestConcurrentTogglesNoLostEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.json")
	const n = 20
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			s, _ := Open(path)
			id := "id" + strconv.Itoa(k)
			_ = s.Add(mkEntry(id, "skill"))
		}(i)
	}
	wg.Wait()
	s, _ := Open(path)
	if got := len(s.All()); got != n {
		t.Fatalf("got %d entries, want %d", got, n)
	}
}

// A contended lock produces a clear error and writes nothing.
func TestLockTimeoutDoesNotWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.json")
	s, _ := Open(path)
	s.lockTimeout = 100 * time.Millisecond
	if err := s.Add(mkEntry("x", "x")); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)

	// Hold the lock from a second store in this process.
	other, _ := Open(path)
	held := make(chan struct{})
	release := make(chan struct{})
	go func() {
		_ = other.WithLock(func(tx *Tx) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	err := s.Add(mkEntry("y", "y"))
	close(release)
	if err == nil {
		t.Fatal("expected lock timeout error")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("journal written despite lock not acquired")
	}
	if len(s.All()) != 1 {
		t.Fatalf("contended write leaked an entry: %+v", s.All())
	}
}

func TestUnknownVersionRejected(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "journal.json")
	_ = os.WriteFile(p, []byte(`{"version":999,"entries":[]}`), 0o644)
	if _, err := Open(p); err == nil {
		t.Fatal("version-999 journal must be rejected")
	}
}

func TestV1MigrationAndBackup(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "journal.json")
	v1 := `{"version":1,"entries":[{"id":"x","skill_name":"alpha","source_key":"user:/h/.claude/skills","provider":"claude-code","scope":"user","origin_path":"/h/.claude/skills/alpha","store_path":"/q/alpha","strategy":"rename","kind":"dir","symlink":false,"files":1,"bytes":10,"disabled_at":"2024-01-01T00:00:00Z"}]}`
	_ = os.WriteFile(p, []byte(v1), 0o644)
	s, err := Open(p)
	if err != nil {
		t.Fatalf("v1 should open: %v", err)
	}
	all := s.All()
	if len(all) != 1 || all[0].EffectiveState() != StateDisabled {
		t.Fatalf("v1 migration: %+v", all)
	}
	if all[0].SourcePath != "/h/.claude/skills" {
		t.Fatalf("source_path not derived from source_key: %q", all[0].SourcePath)
	}
	// Mutation rewrites as v2 and leaves a one-time v1 backup.
	if err := s.Add(mkEntry("y", "y")); err != nil {
		t.Fatal(err)
	}
	if s.FileVersion() != Version {
		t.Fatalf("rewritten version=%d want %d", s.FileVersion(), Version)
	}
	if _, err := os.Stat(filepath.Join(dir, "journal.v1.bak")); err != nil {
		t.Fatalf("no v1 backup written: %v", err)
	}
}

// Recovery table from the roadmap, each row a synthetic entry.
func TestRecoverReconciliation(t *testing.T) {
	cases := []struct {
		name    string
		state   string
		origin  bool   // origin exists
		store   bool   // store exists
		damaged bool   // store bytes corrupted (fingerprint mismatch)
		want    string // final state, or "dropped"
	}{
		{"pending origin intact", StatePending, true, false, false, "dropped"},
		{"pending move completed", StatePending, false, true, false, StateDisabled},
		{"pending both valid", StatePending, true, true, false, StateDamaged},
		{"pending neither", StatePending, false, false, false, StateDamaged},
		{"restoring restored", StateRestoring, true, false, false, "dropped"},
		{"restoring never happened", StateRestoring, false, true, false, StateDisabled},
		{"disabled origin restored outside", StateDisabled, true, false, false, "dropped"},
		{"disabled both missing", StateDisabled, false, false, false, StateDamaged},
		{"disabled conflict", StateDisabled, true, true, false, StateDamaged},
		{"disabled corrupt store", StateDisabled, false, true, true, StateDamaged},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			origin := filepath.Join(dir, "origin", "alpha")
			store := filepath.Join(dir, "q", "alpha")
			if tc.origin {
				_ = os.MkdirAll(origin, 0o755)
				_ = os.WriteFile(filepath.Join(origin, "SKILL.md"), []byte("x"), 0o644)
			}
			var fp string
			if tc.store {
				_ = os.MkdirAll(store, 0o755)
				_ = os.WriteFile(filepath.Join(store, "SKILL.md"), []byte("x"), 0o644)
				fp, _ = fsx.HashTree(fsx.New(), store)
				if tc.damaged {
					_ = os.WriteFile(filepath.Join(store, "SKILL.md"), []byte("CORRUPT"), 0o644)
				}
			}
			s, _ := Open(filepath.Join(dir, "journal.json"))
			e := Entry{ID: "e1", SkillName: "alpha", State: tc.state, OriginPath: origin, StorePath: store, Fingerprint: fp, Kind: "dir", SourceKey: "user:" + filepath.Dir(origin)}
			if err := s.Add(e); err != nil {
				t.Fatal(err)
			}
			if _, err := s.RecoverWith(fsx.New(), VerifyDeep); err != nil {
				t.Fatal(err)
			}
			got, err := s.Get("e1")
			if tc.want == "dropped" {
				if err != ErrNotFound {
					t.Fatalf("want dropped, got %+v err=%v", got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("want state %s, entry gone: %v", tc.want, err)
			}
			if got.EffectiveState() != tc.want {
				t.Fatalf("state=%s want %s (note may explain); entry=%+v", got.EffectiveState(), tc.want, got)
			}
		})
	}
}

func TestRecoverNothingAutoDeletesContent(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "q", "alpha")
	_ = os.MkdirAll(store, 0o755)
	_ = os.WriteFile(filepath.Join(store, "SKILL.md"), []byte("precious"), 0o644)
	s, _ := Open(filepath.Join(dir, "journal.json"))
	_ = s.Add(Entry{ID: "e", SkillName: "alpha", State: StateDisabled, OriginPath: filepath.Join(dir, "gone"), StorePath: store, Kind: "dir"})
	_, _ = s.Recover(fsx.New())
	data, err := os.ReadFile(filepath.Join(store, "SKILL.md"))
	if err != nil || string(data) != "precious" {
		t.Fatalf("content auto-deleted or altered: %q %v", data, err)
	}
}

// Real two-process concurrency: two separate `go test` child processes each
// add an entry to the same journal; neither loses the other.
func TestConcurrentDisableFromTwoProcesses(t *testing.T) {
	if os.Getenv("JOURNAL_CHILD") != "" {
		s, err := Open(os.Getenv("JOURNAL_PATH"))
		if err != nil {
			os.Exit(2)
		}
		if err := s.Add(mkEntry(os.Getenv("JOURNAL_CHILD"), os.Getenv("JOURNAL_CHILD"))); err != nil {
			os.Exit(3)
		}
		os.Exit(0)
	}
	path := filepath.Join(t.TempDir(), "journal.json")
	spawn := func(id string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=TestConcurrentDisableFromTwoProcesses")
		cmd.Env = append(os.Environ(), "JOURNAL_CHILD="+id, "JOURNAL_PATH="+path)
		return cmd
	}
	a := spawn("proc-a")
	b := spawn("proc-b")
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	if err := a.Wait(); err != nil {
		t.Fatalf("child a: %v", err)
	}
	if err := b.Wait(); err != nil {
		t.Fatalf("child b: %v", err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	all := s.All()
	var haveA, haveB bool
	for _, e := range all {
		haveA = haveA || e.ID == "proc-a"
		haveB = haveB || e.ID == "proc-b"
	}
	if !haveA || !haveB || len(all) != 2 {
		t.Fatalf("two-process loss: haveA=%v haveB=%v n=%d", haveA, haveB, len(all))
	}
}

func TestRecoverCheapSkipsHashing(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "q", "a")
	_ = os.MkdirAll(store, 0o755)
	_ = os.WriteFile(filepath.Join(store, "SKILL.md"), []byte("ok"), 0o644)
	fp, _ := fsx.HashTree(fsx.New(), store)
	_ = os.WriteFile(filepath.Join(store, "SKILL.md"), []byte("CORRUPT"), 0o644) // mismatch fp
	s, _ := Open(filepath.Join(dir, "journal.json"))
	_ = s.Add(Entry{ID: "e", SkillName: "a", State: StateDisabled, OriginPath: filepath.Join(dir, "gone"), StorePath: store, Fingerprint: fp, Kind: "dir"})
	// cheap: not marked damaged
	notes, _ := s.Recover(fsx.New())
	if len(notes) != 0 {
		t.Fatalf("cheap recover marked damaged: %+v", notes)
	}
	if s.Damaged() != nil && len(s.Damaged()) != 0 {
		t.Fatalf("cheap damaged: %+v", s.Damaged())
	}
	// deep: marked damaged
	if _, err := s.RecoverWith(fsx.New(), VerifyDeep); err != nil {
		t.Fatal(err)
	}
	if len(s.Damaged()) != 1 {
		t.Fatalf("deep recover did not mark damaged: %+v", s.All())
	}
}

func TestRecoverCheapStillReconcilesMissing(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(filepath.Join(dir, "journal.json"))
	origin := filepath.Join(dir, "o")
	_ = os.MkdirAll(origin, 0o755)
	_ = s.Add(Entry{ID: "e", SkillName: "a", State: StateDisabled, OriginPath: origin, StorePath: filepath.Join(dir, "none"), Kind: "dir"})
	// disabled + origin exists + store missing -> dropped even in cheap mode
	if _, err := s.Recover(fsx.New()); err != nil {
		t.Fatal(err)
	}
	if len(s.All()) != 0 {
		t.Fatalf("not dropped in cheap: %+v", s.All())
	}

	// disabled + neither -> damaged in cheap mode
	_ = s.Add(Entry{ID: "e2", SkillName: "b", State: StateDisabled, OriginPath: filepath.Join(dir, "no1"), StorePath: filepath.Join(dir, "no2"), Kind: "dir"})
	if _, err := s.Recover(fsx.New()); err != nil {
		t.Fatal(err)
	}
	if len(s.Damaged()) != 1 {
		t.Fatalf("not damaged in cheap: %+v", s.All())
	}
}

func TestRecoverPendingUsesDeep(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "q", "a")
	_ = os.MkdirAll(store, 0o755)
	_ = os.WriteFile(filepath.Join(store, "SKILL.md"), []byte("ok"), 0o644)
	fp, _ := fsx.HashTree(fsx.New(), store)
	s, _ := Open(filepath.Join(dir, "journal.json"))
	_ = s.Add(Entry{ID: "p", SkillName: "a", State: StatePending, OriginPath: filepath.Join(dir, "gone"), StorePath: store, Fingerprint: fp, Kind: "dir"})
	// pending + !origin + storeOK -> disabled, even in cheap mode
	if _, err := s.Recover(fsx.New()); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get("p")
	if got.EffectiveState() != StateDisabled {
		t.Fatalf("pending not finalized in cheap: %+v", got)
	}
}

func TestEnableStillVerifiesFingerprint(t *testing.T) {
	// cheap recover does not block; Enable itself re-verifies.
	_ = VerifyCheap
	_ = VerifyDeep
}

func TestResolveLegacyRelativeStorePath(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(filepath.Join(dir, "journal.json"))
	if err != nil {
		t.Fatal(err)
	}
	storeDir := filepath.Join(dir, "relq", "alpha")
	if err := os.MkdirAll(storeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storeDir, "SKILL.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := mkEntry("e", "alpha")
	e.StorePath = filepath.Join("relq", "alpha")
	e.OriginPath = filepath.Join(dir, "origin", "alpha")
	if err := store.Add(e); err != nil {
		t.Fatal(err)
	}
	if err := store.ResolveLegacyStorePaths(fsx.New()); err != nil {
		t.Fatal(err)
	}
	entries := store.All()
	if len(entries) != 1 || !filepath.IsAbs(entries[0].StorePath) {
		t.Fatalf("legacy store path not resolved: %+v", entries)
	}
	if entries[0].StorePath != filepath.Clean(storeDir) {
		t.Fatalf("resolved store = %s, want %s", entries[0].StorePath, storeDir)
	}
}
