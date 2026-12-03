package catalog

import "strings"

// AgentMatches reports whether an agent id reads source s (case-insensitive).
// This is the single shared agent-matching helper used by list, off, on, and
// status.
func AgentMatches(s Source, agent string) bool {
	if agent == "" {
		return true
	}
	for _, a := range s.Agents {
		if strings.EqualFold(a, agent) {
			return true
		}
	}
	return false
}

// Readers returns the sorted agent ids that read source s. It never returns
// empty for a provider-owned source: ownership itself implies reading.
func Readers(s Source) []string {
	if len(s.Agents) > 0 {
		return append([]string(nil), s.Agents...)
	}
	if s.Provider != "" {
		return []string{s.Provider}
	}
	return nil
}

// Shared reports whether more than one agent reads source s.
func Shared(s Source) bool { return len(Readers(s)) > 1 }
