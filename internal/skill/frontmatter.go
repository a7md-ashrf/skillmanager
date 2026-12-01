package skill

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// Frontmatter is the YAML header of a SKILL.md, per the Agent Skills spec.
// Unknown fields are ignored on purpose: agents ignore them too.
type Frontmatter struct {
	Name          string            `yaml:"name"`
	Description   string            `yaml:"description"`
	License       string            `yaml:"license"`
	Compatibility string            `yaml:"compatibility"`
	AllowedTools  StringList        `yaml:"allowed-tools"`
	Metadata      map[string]string `yaml:"metadata"`
}

// StringList accepts either a YAML sequence or a comma-separated string.
type StringList []string

// UnmarshalYAML implements yaml.Unmarshaler.
func (s *StringList) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		var v string
		if err := node.Decode(&v); err != nil {
			return err
		}
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				*s = append(*s, part)
			}
		}
	case yaml.SequenceNode:
		for _, item := range node.Content {
			var v string
			if err := item.Decode(&v); err != nil {
				return err
			}
			*s = append(*s, v)
		}
	}
	return nil
}

// ParseFrontmatter splits a Markdown document into its YAML frontmatter and
// body. A missing frontmatter block is not an error.
func ParseFrontmatter(data []byte) (Frontmatter, string, error) {
	var fm Frontmatter
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, "---") {
		return fm, text, nil
	}
	rest := strings.TrimPrefix(text, "---")
	rest = strings.TrimPrefix(rest, "\n")
	end := strings.Index(rest, "\n---")
	if end < 0 {
		// Unterminated block: treat the whole file as body rather than failing.
		return fm, text, fmt.Errorf("unterminated frontmatter")
	}
	header := rest[:end]
	body := rest[end+len("\n---"):]
	body = strings.TrimPrefix(body, "\n")
	if err := yaml.Unmarshal([]byte(header), &fm); err != nil {
		return fm, body, fmt.Errorf("parse frontmatter: %w", err)
	}
	return fm, body, nil
}
