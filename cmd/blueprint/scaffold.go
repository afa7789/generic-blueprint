package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// scaffoldOptions is everything the clone needs; every field is derived from
// the checkout before the first file is written.
type scaffoldOptions struct {
	src          string   // Blueprint checkout being cloned
	dst          string   // directory being created
	shellModule  string   // module path of the cloned shell
	module       string   // module path of the generated backend
	identityFrom string   // identity token in the checkout, e.g. blueprint
	identity     string   // identity token of the project, e.g. acme_shop
	kits         []string // kit modules the shell requires
}

// scaffold clones the shell and rewrites the clone; it returns the file count.
func scaffold(o scaffoldOptions) (int, error) {
	copied, err := copyShell(o)
	if err != nil {
		return 0, err
	}
	if err := rewriteGoMod(o); err != nil {
		return 0, err
	}
	if err := rewriteBackendDockerfile(o); err != nil {
		return 0, err
	}
	if err := addKitMount(o); err != nil {
		return 0, err
	}
	if err := renameIdentityFiles(o); err != nil {
		return 0, err
	}
	return copied, nil
}

func copyShell(o scaffoldOptions) (int, error) {
	copied := 0
	err := filepath.WalkDir(o.src, func(src string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(o.src, src)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if entry.IsDir() {
			if skipDir(rel) {
				return fs.SkipDir
			}
			return os.MkdirAll(filepath.Join(o.dst, rel), 0o755)
		}
		if skipFile(rel) {
			return nil
		}
		if err := copyFile(o, src, rel); err != nil {
			return err
		}
		copied++
		return nil
	})
	if err != nil {
		return 0, err
	}
	return copied, nil
}

// skipDir keeps the distribution, the tooling and the runtime state out of the
// clone. The interesting entry is backend/kit: the kits are imported, never
// copied.
func skipDir(rel string) bool {
	switch filepath.Base(rel) {
	case ".git", ".buildmap", ".claude", ".dagrobin", ".rtk", ".ux-review", "node_modules", "dist":
		return true
	}
	switch rel {
	case "build", "cmd", "backend/kit", "backend/tmp", "backend/uploads",
		"e2e/test-results", "e2e/playwright-report",
		"e2e/recorder/reports", "e2e/visual/run-output":
		return true
	}
	return false
}

// skipFile drops secrets and the workspace files: the clone is a plain module
// repository, so go.work is not part of it.
func skipFile(rel string) bool {
	base := filepath.Base(rel)
	switch base {
	case ".DS_Store", "go.work", "go.work.sum", ".deploy.env":
		return true
	}
	if strings.HasPrefix(base, ".env") && !strings.HasSuffix(base, ".example") {
		return true
	}
	return strings.HasSuffix(base, ".swp")
}

func copyFile(o scaffoldOptions, src, rel string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	// A compiled binary dropped by a local `go build` is not part of the shell.
	if !isTextFile(rel) && info.Mode().Perm()&0o111 != 0 {
		return nil
	}
	dst := filepath.Join(o.dst, filepath.FromSlash(rel))
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if isTextFile(rel) {
		data = rewriteText(rel, data, o)
	}
	return os.WriteFile(dst, data, info.Mode().Perm())
}

// rewriteText applies the two rewrites of the clone: the shell module path
// wherever it appears, and the operational identity in the files that carry it
// (compose, deploy scripts, CI, package manifests).
func rewriteText(rel string, data []byte, o scaffoldOptions) []byte {
	text := string(data)
	if strings.Contains(text, o.shellModule) {
		text = strings.ReplaceAll(text, o.shellModule, o.module)
	}
	if !identityScope(rel) || !containsToken(text, o.identityFrom) {
		return []byte(text)
	}
	mark := kitPrefix(o.kits)
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		// Kit module paths are the published contract: never renamed.
		if mark != "" && strings.Contains(line, mark) {
			continue
		}
		lines[i] = replaceToken(line, o.identityFrom, o.identity)
	}
	return []byte(strings.Join(lines, "\n"))
}

// identityScope is the operational surface of the clone: the files whose strings
// decide what runs where. Documentation and the frontend keep the upstream
// name of the product they were built on.
func identityScope(rel string) bool {
	switch rel {
	case "Makefile", "docker-compose.yml", ".gitignore", "package.json", "package-lock.json":
		return true
	}
	return strings.HasPrefix(rel, "scripts/") || strings.HasPrefix(rel, ".github/")
}

func replaceToken(text, from, to string) string {
	text = strings.ReplaceAll(text, from, to)
	text = strings.ReplaceAll(text, upperFirst(from), upperFirst(to))
	return strings.ReplaceAll(text, strings.ToUpper(from), strings.ToUpper(to))
}

func containsToken(text, token string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(token))
}

func upperFirst(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// kitPrefix is the directory the kit modules share, used to protect their
// module paths from the identity rewrite.
func kitPrefix(kits []string) string {
	if len(kits) == 0 {
		return ""
	}
	first := kits[0]
	return first[:strings.LastIndex(first, "/")+1]
}

// parseShellGoMod reads the module path of the shell and the kit modules it
// requires, so the clone follows the checkout instead of a hardcoded list.
func parseShellGoMod(path string) (module string, kits []string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	inRequire := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "require (":
			inRequire = true
		case trimmed == ")":
			inRequire = false
		case inRequire:
			if fields := strings.Fields(trimmed); len(fields) == 2 && strings.Contains(fields[0], "/kit/") {
				kits = append(kits, fields[0])
			}
		case strings.HasPrefix(trimmed, "module "):
			module = strings.TrimSpace(strings.TrimPrefix(trimmed, "module "))
		}
	}
	if module == "" {
		return "", nil, fmt.Errorf("%s has no module directive", path)
	}
	return module, kits, nil
}

// rewriteGoMod retargets the kit replace directives at the checkout they come
// from and replaces the comment that claimed the kits live inside this folder.
func rewriteGoMod(o scaffoldOptions) error {
	path := filepath.Join(o.dst, "backend", "go.mod")
	lines, err := readLines(path)
	if err != nil {
		return err
	}
	kitRoot := filepath.Join(o.src, "backend", "kit")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		switch {
		case strings.HasPrefix(trimmed, "module "):
			out = append(out, "module "+o.module)
		case strings.HasPrefix(trimmed, "// Kit modules are separate Go modules"):
			out = append(out,
				"// Kit modules are imported, never copied: the replace directives below",
				"// point at the kit tree of the Blueprint checkout this project was",
				"// generated from ("+kitRoot+").",
			)
			for i+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i+1]), "//") {
				i++
			}
		case strings.Contains(trimmed, "=> ./kit/"):
			out = append(out, kitReplace(lines[i], kitRoot))
		default:
			out = append(out, lines[i])
		}
	}
	return writeLines(path, out)
}

// kitReplace retargets one replace directive, keeping the line's own layout so
// the generated go.mod stays canonically formatted.
func kitReplace(line, kitRoot string) string {
	arrow := strings.Index(line, "=>")
	if arrow < 0 {
		return line
	}
	target := strings.TrimSpace(line[arrow+len("=>"):])
	return line[:arrow+len("=>")] + " " + filepath.Join(kitRoot, filepath.Base(target))
}

// rewriteBackendDockerfile drops the two build steps that assume the kit tree is
// inside the build context: in a generated project it is not, so the container
// reads the checkout through the bind mount addKitMount adds.
func rewriteBackendDockerfile(o scaffoldOptions) error {
	path := filepath.Join(o.dst, "backend", "Dockerfile")
	lines, err := readLines(path)
	if err != nil {
		return err
	}
	out := make([]string, 0, len(lines))
	skip := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "# The kit modules are separate Go modules wired through"):
			out = append(out,
				"# The kit modules live outside this build context: go.mod replaces them with",
				"# the Blueprint checkout, which docker-compose mounts read-only at that path.",
			)
			skip = true
		case skip:
			if trimmed == "RUN go mod download" {
				skip = false
			}
		default:
			out = append(out, line)
		}
	}
	return writeLines(path, out)
}

// addKitMount makes the kit tree visible inside every dev container at the path
// the generated go.mod replaces to. All services that run the generated backend
// module — backend, worker and telegram-emulator — share the go_mod_cache anchor
// and the rewritten backend/go.mod, so the mount is attached to every occurrence.
// A bind mount keeps each kit in its own module tree: they are imported, never
// copied. Missing the anchor means the compose layout changed under us, so the
// rewrite fails instead of silently leaving containers unbuildable.
func addKitMount(o scaffoldOptions) error {
	path := filepath.Join(o.dst, "docker-compose.yml")
	lines, err := readLines(path)
	if err != nil {
		return err
	}
	const anchor = "      - go_mod_cache:/go/pkg/mod"
	kitRoot := filepath.Join(o.src, "backend", "kit")
	out := make([]string, 0, len(lines)+3)
	matches := 0
	for _, line := range lines {
		out = append(out, line)
		if line != anchor {
			continue
		}
		matches++
		out = append(out,
			"      # Kit modules are imported from the Blueprint checkout (see backend/go.mod):",
			"      # mounting keeps them in their own module tree instead of copying them.",
			"      - "+kitRoot+":"+kitRoot+":ro",
		)
	}
	if matches == 0 {
		return fmt.Errorf("addKitMount: %s: anchor %q not found, compose layout changed", path, anchor)
	}
	return writeLines(path, out)
}

// renameIdentityFiles renames the files whose own name carries the identity —
// systemd units, the Grafana dashboard, the CI identity file. Their references
// were rewritten in the same pass, so the rename keeps them resolvable.
func renameIdentityFiles(o scaffoldOptions) error {
	for _, root := range []string{filepath.Join(o.dst, "scripts"), filepath.Join(o.dst, ".github")} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !containsToken(entry.Name(), o.identityFrom) {
				return nil
			}
			return os.Rename(path, filepath.Join(filepath.Dir(path), replaceToken(entry.Name(), o.identityFrom, o.identity)))
		})
		if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// isTextFile limits the rewrites to files that are actually text; everything
// else is copied byte for byte.
func isTextFile(rel string) bool {
	switch filepath.Base(rel) {
	case "Makefile", "Dockerfile", ".gitignore", ".dockerignore", ".releaserc", "LICENSE":
		return true
	}
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".go", ".mod", ".sum", ".work", ".md", ".yml", ".yaml", ".json", ".sh",
		".py", ".ts", ".js", ".vue", ".html", ".css", ".conf", ".service", ".timer",
		".example", ".toml", ".sql", ".txt", ".golden", ".svg", ".env":
		return true
	}
	return false
}

func readLines(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return strings.Split(string(data), "\n"), nil
}

func writeLines(path string, lines []string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")), info.Mode().Perm())
}
