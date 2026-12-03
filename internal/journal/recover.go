package journal

import (
	"os"
	"path/filepath"

	"skillmanager/internal/fsx"
)

// RecoveryNote reports what reconciliation did (or could not safely do) for
// one entry. Ambiguous states are marked damaged, never auto-repaired; nothing
// is ever deleted from the quarantine automatically.
type RecoveryNote struct {
	EntryID string `json:"entry_id"`
	Skill   string `json:"skill"`
	State   string `json:"state"`  // state before reconciliation
	Action  string `json:"action"` // dropped, marked-disabled, marked-damaged, kept, unchanged
	Detail  string `json:"detail,omitempty"`
}

// VerifyMode controls how deeply Recover checks the quarantined copy.
type VerifyMode int

const (
	// VerifyCheap does cheap reconciliation: fsx.Exists only. `pending`/
	// `restoring` crash states are always checked deeply; `disabled` entries
	// are only reconciled on clearly-missing origin/store. Fingerprint-mismatch
	// `damaged` is deferred to VerifyDeep. `on` re-verifies before moving.
	VerifyCheap VerifyMode = iota
	// VerifyDeep additionally hashes the quarantined tree and compares it to
	// the recorded fingerprint. Used by `status`, `doctor`, `on`, recovery fix.
	VerifyDeep
)

// Recover reconciles every journal entry against the filesystem, under the
// lock, applying only unambiguous safe repairs and marking ambiguous states
// damaged. It returns a note per entry that was not simply already-correct.
// Cheap mode is the default; see VerifyMode.
func (s *Store) Recover(fsys fsx.FS) ([]RecoveryNote, error) {
	return s.RecoverWith(fsys, VerifyCheap)
}

// RecoverWith is Recover with an explicit verification depth.
func (s *Store) RecoverWith(fsys fsx.FS, mode VerifyMode) ([]RecoveryNote, error) {
	return s.RecoverMatchingWith(fsys, mode, nil)
}

// RecoverMatchingWith is RecoverWith with deep verification limited to entries
// for which match returns true. Cheap reconciliation still runs for every entry,
// and pending/restoring entries are always checked deeply. This avoids hashing
// an entire quarantine to report on one skill.
func (s *Store) RecoverMatchingWith(fsys fsx.FS, mode VerifyMode, match func(Entry) bool) ([]RecoveryNote, error) {
	var notes []RecoveryNote
	err := s.WithLock(func(tx *Tx) error {
		for _, e := range tx.Entries() {
			entryMode := mode
			if match != nil && mode == VerifyDeep && !match(e) {
				entryMode = VerifyCheap
			}
			note, changed, newState, drop := reconcile(fsys, e, entryMode)
			if !changed {
				continue
			}
			notes = append(notes, note)
			if drop {
				if err := tx.Delete(e.ID); err != nil {
					return err
				}
				continue
			}
			e.State = newState
			if err := tx.Put(e); err != nil {
				return err
			}
		}
		return nil
	})
	return notes, err
}

// reconcile applies the recovery table for one entry. changed=false means the
// entry is already in a consistent state.
func reconcile(fsys fsx.FS, e Entry, mode VerifyMode) (note RecoveryNote, changed bool, newState string, drop bool) {
	note = RecoveryNote{EntryID: e.ID, Skill: e.SkillName, State: e.EffectiveState()}
	origin := fsx.Exists(fsys, e.OriginPath)
	store := fsx.Exists(fsys, e.StorePath)
	// Cheap mode: presence only for `disabled`; `pending`/`restoring` crash
	// states are always checked deeply. Never downgrade a `pending`.
	deep := mode == VerifyDeep || e.EffectiveState() != StateDisabled
	storeOK := store
	if deep {
		storeOK = store && storeMatches(fsys, e)
	}

	switch e.EffectiveState() {
	case StatePending:
		switch {
		case origin && !store:
			// Move never happened; drop the intent.
			note.Action, note.Detail = "dropped", "move never happened; origin intact"
			return note, true, "", true
		case !origin && storeOK:
			note.Action, note.Detail = "marked-disabled", "move completed; finalizing"
			return note, true, StateDisabled, false
		case !origin && store && !storeOK:
			note.Action, note.Detail = "marked-damaged", "move completed but quarantined copy does not match fingerprint"
			return note, true, StateDamaged, false
		default: // origin && store, or neither
			if !origin && !store && !filepath.IsAbs(e.StorePath) {
				// A relative legacy path cannot be assessed from every cwd;
				// don't mark damaged solely for that reason.
				return note, false, "", false
			}
			note.Action, note.Detail = "marked-damaged", damagedDetail(origin, store, "pending")
			return note, true, StateDamaged, false
		}

	case StateRestoring:
		switch {
		case origin && !store:
			note.Action, note.Detail = "dropped", "restore completed"
			return note, true, "", true
		case !origin && store:
			note.Action, note.Detail = "marked-disabled", "restore never happened; still quarantined"
			return note, true, StateDisabled, false
		default:
			if !origin && !store && !filepath.IsAbs(e.StorePath) {
				return note, false, "", false
			}
			note.Action, note.Detail = "marked-damaged", damagedDetail(origin, store, "restoring")
			return note, true, StateDamaged, false
		}

	default: // disabled or damaged
		if e.EffectiveState() == StateDamaged {
			// Stay visible; never auto-repair a damaged entry.
			return note, false, "", false
		}
		switch {
		case origin && !store:
			note.Action, note.Detail = "dropped", "already restored outside the tool; dropping stale entry"
			return note, true, "", true
		case !origin && !store:
			if !filepath.IsAbs(e.StorePath) {
				// Relative legacy path: cannot assess; ResolveLegacyStorePaths
				// should rewrite it when the copy can be found.
				return note, false, "", false
			}
			note.Action, note.Detail = "marked-damaged", "neither origin nor quarantined copy exists"
			return note, true, StateDamaged, false
		case origin && store:
			note.Action, note.Detail = "marked-damaged", "origin reappeared while a quarantined copy exists; conflict"
			return note, true, StateDamaged, false
		case !origin && store && e.Fingerprint != "" && !storeOK:
			if !deep {
				return note, false, "", false // fingerprint check deferred to deep verify
			}
			note.Action, note.Detail = "marked-damaged", "quarantined copy no longer matches its fingerprint"
			return note, true, StateDamaged, false
		default:
			return note, false, "", false
		}
	}
}

func damagedDetail(origin, store bool, state string) string {
	switch {
	case !origin && !store:
		return state + ": neither origin nor quarantined copy exists"
	case origin && store:
		return state + ": both origin and quarantined copy exist"
	}
	return state + ": inconsistent"
}

func storeMatches(fsys fsx.FS, e Entry) bool {
	if !skillResolvable(fsys, e) {
		return false
	}
	if e.Fingerprint == "" {
		// Unverified (v1) entry: presence is the best we can check.
		return true
	}
	got, err := fsx.HashTree(fsys, e.StorePath)
	return err == nil && got == e.Fingerprint
}

// skillResolvable checks a symlinked-dir / directory-form quarantined skill
// still resolves (target + SKILL.md). The link is managed; the target is not
// moved. A vanished target => not intact.
func skillResolvable(fsys fsx.FS, e Entry) bool {
	if e.Kind == "file" {
		return fsx.Exists(fsys, e.StorePath)
	}
	if !fsx.Exists(fsys, e.StorePath+string(os.PathSeparator)+"SKILL.md") {
		if _, err := fsys.Stat(e.StorePath); err != nil {
			return false
		}
		return fsx.Exists(fsys, e.StorePath+string(os.PathSeparator)+"SKILL.md")
	}
	return true
}
