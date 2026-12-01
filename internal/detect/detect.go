// Package detect identifies a project's language and framework from the
// manifest files at its root, for the icon shown in the TUI.
package detect

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"skillmanager/internal/fsx"
)

// Info is what could be detected about a project.
type Info struct {
	Language  string
	Framework string
	Icon      string
	Badges    []string
}

var markers = []string{
	".git",
	"go.mod", "package.json", "tsconfig.json", "Cargo.toml",
	"pyproject.toml", "requirements.txt", "Pipfile",
	"composer.json", "Gemfile", "pom.xml", "build.gradle", "build.gradle.kts",
	"pubspec.yaml", "mix.exs", "Dockerfile",
}

// Markers returns the files that make a directory look like a project.
func Markers() []string { return append([]string(nil), markers...) }

// LooksLikeProject reports whether dir contains any project marker.
func LooksLikeProject(f fsx.FS, dir string) bool {
	for _, m := range markers {
		if fsx.Exists(f, filepath.Join(dir, m)) {
			return true
		}
	}
	return false
}

// Detect returns the best guess for a project root.
func Detect(f fsx.FS, root string) Info {
	has := func(name string) bool { return fsx.Exists(f, filepath.Join(root, name)) }

	var info Info

	switch {
	case has("Cargo.toml"):
		info.Language = "Rust"
		info.Framework = cargoFramework(f, root)
		info.Icon = "rust"
	case has("go.mod"):
		info.Language = "Go"
		info.Framework = goFramework(f, root)
		info.Icon = "go"
	case has("composer.json"):
		info.Language = "PHP"
		info.Framework = ""
		info.Icon = "php"
	case has("Gemfile"):
		info.Language = "Ruby"
		info.Icon = "ruby"
	case has("mix.exs"):
		info.Language = "Elixir"
		info.Icon = "elixir"
	case has("pubspec.yaml"):
		info.Language = "Dart"
		info.Framework = "Flutter"
		info.Icon = "flutter"
	case has("pom.xml") || has("build.gradle") || has("build.gradle.kts"):
		info.Language = "Java"
		info.Icon = "java"
	case has("package.json"):
		info = jsInfo(f, root)
	case pythonMarkers(f, root):
		info.Language = "Python"
		info.Framework = pythonFramework(f, root)
		info.Icon = "python"
	}

	// C# projects use .csproj/.sln files with arbitrary names.
	if info.Language == "" {
		if entries, err := f.ReadDir(root); err == nil {
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".csproj") || strings.HasSuffix(e.Name(), ".sln") {
					info.Language = "C#"
					info.Icon = "csharp"
					break
				}
			}
		}
	}

	if info.Icon == "" {
		info.Icon = "project"
	}
	if info.Language == "" {
		info.Language = ""
	}
	if has("Dockerfile") || has("docker-compose.yml") || has("compose.yml") || has("compose.yaml") {
		info.Badges = append(info.Badges, "docker")
	}
	for name, badge := range map[string]string{
		"pnpm-workspace.yaml": "monorepo",
		"turbo.json":          "turbo",
		"bun.lockb":           "bun",
		"pnpm-lock.yaml":      "pnpm",
		"yarn.lock":           "yarn",
		"package-lock.json":   "npm",
		"go.sum":              "go modules",
	} {
		if has(name) {
			info.Badges = append(info.Badges, badge)
		}
	}
	return info
}

func jsInfo(f fsx.FS, root string) Info {
	info := Info{Language: "JavaScript", Icon: "javascript"}

	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if data, err := f.ReadFile(filepath.Join(root, "package.json")); err == nil {
		_ = json.Unmarshal(data, &pkg)
	}
	deps := map[string]bool{}
	for k := range pkg.Dependencies {
		deps[k] = true
	}
	for k := range pkg.DevDependencies {
		deps[k] = true
	}

	type candidate struct {
		dep, name, icon string
	}
	// Order matters: pick the most specific framework first.
	candidates := []candidate{
		{"next", "Next.js", "next"},
		{"nuxt", "Nuxt", "nuxt"},
		{"@remix-run/react", "Remix", "remix"},
		{"@sveltejs/kit", "SvelteKit", "svelte"},
		{"svelte", "Svelte", "svelte"},
		{"astro", "Astro", "astro"},
		{"@angular/core", "Angular", "angular"},
		{"vue", "Vue", "vue"},
		{"solid-js", "Solid", "solid"},
		{"react-native", "React Native", "react"},
		{"expo", "Expo", "react"},
		{"react", "React", "react"},
		{"electron", "Electron", "electron"},
		{"@nestjs/core", "NestJS", "node"},
	}
	for _, c := range candidates {
		if deps[c.dep] {
			info.Framework = c.name
			info.Icon = c.icon
			break
		}
	}

	if fsx.Exists(f, filepath.Join(root, "tsconfig.json")) || deps["typescript"] {
		info.Language = "TypeScript"
		if info.Framework == "" {
			info.Icon = "typescript"
		}
	}
	if info.Framework == "" {
		for _, name := range []string{"express", "fastify", "koa", "hono"} {
			if deps[name] {
				info.Framework = strings.Title(name) //nolint:staticcheck // fine for display
				break
			}
		}
	}
	return info
}

func cargoFramework(f fsx.FS, root string) string {
	data, err := f.ReadFile(filepath.Join(root, "Cargo.toml"))
	if err != nil {
		return ""
	}
	for _, c := range []struct{ dep, name string }{
		{"tauri", "Tauri"},
		{"axum", "Axum"},
		{"actix-web", "Actix"},
		{"bevy", "Bevy"},
		{"rocket", "Rocket"},
	} {
		if strings.Contains(string(data), c.dep) {
			return c.name
		}
	}
	return ""
}

func goFramework(f fsx.FS, root string) string {
	data, err := f.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	for _, c := range []struct{ dep, name string }{
		{"gin-gonic/gin", "Gin"},
		{"labstack/echo", "Echo"},
		{"gofiber/fiber", "Fiber"},
		{"go-chi/chi", "Chi"},
		{"charmbracelet/bubbletea", "Bubble Tea"},
	} {
		if strings.Contains(string(data), c.dep) {
			return c.name
		}
	}
	return ""
}

func pythonMarkers(f fsx.FS, root string) bool {
	for _, name := range []string{"pyproject.toml", "requirements.txt", "Pipfile", "setup.py"} {
		if fsx.Exists(f, filepath.Join(root, name)) {
			return true
		}
	}
	return false
}

func pythonFramework(f fsx.FS, root string) string {
	var blob string
	for _, name := range []string{"pyproject.toml", "requirements.txt", "Pipfile"} {
		if data, err := f.ReadFile(filepath.Join(root, name)); err == nil {
			blob += strings.ToLower(string(data))
		}
	}
	for _, c := range []struct{ dep, name string }{
		{"django", "Django"},
		{"fastapi", "FastAPI"},
		{"flask", "Flask"},
		{"streamlit", "Streamlit"},
		{"pytorch", "PyTorch"},
	} {
		if strings.Contains(blob, c.dep) {
			return c.name
		}
	}
	return ""
}
