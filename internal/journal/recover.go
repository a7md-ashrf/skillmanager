package journal

import (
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

// Recover reconciles every journal entry against the filesystem, under the
// lock, applying only unambiguous safe repairs and marking ambiguous states
// damaged. It returns a note per entry that was not simply already-correct.
func (s *Store) Recover(fsys fsx.FS) ([]RecoveryNote, error) {
	var notes []RecoveryNote
	err := s.WithLock(func(tx *Tx) error {
		for _, e := range tx.Entries() {
			note, changed, newState, drop := reconcile(fsys, e)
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
func reconcile(fsys fsx.FS, e Entry) (note RecoveryNote, changed bool, newState string, drop bool) {
	note = RecoveryNote{EntryID: e.ID, Skill: e.SkillName, State: e.EffectiveState()}
	origin := fsx.Exists(fsys, e.OriginPath)
	store := fsx.Exists(fsys, e.StorePath)
	storeOK := store && storeMatches(fsys, e)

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
			note.Action, note.Detail = "marked-damaged", "neither origin nor quarantined copy exists"
			return note, true, StateDamaged, false
		case origin && store:
			note.Action, note.Detail = "marked-damaged", "origin reappeared while a quarantined copy exists; conflict"
			return note, true, StateDamaged, false
		case !origin && store && e.Fingerprint != "" && !storeOK:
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
	if e.Fingerprint == "" {
		// Unverified (v1) entry: presence is the best we can check.
		return fsx.Exists(fsys, e.StorePath)
	}
	got, err := fsx.HashTree(fsys, e.StorePath)
	return err == nil && got == e.Fingerprint
}
