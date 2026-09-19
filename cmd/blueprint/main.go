// Command blueprint scaffolds a new project from the Blueprint shell.
//
// The generated project is a clone of the shell (backend/cmd, backend/internal,
// backend/migrations, frontend, scripts, compose, CI) with its Go module path
// and its operational identity rewritten. The kit modules under backend/kit are
// never copied: the generated backend/go.mod requires them and replaces them
// with the kit tree of the checkout this command ran in.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

const usageText = `blueprint — scaffold a new project from the Blueprint shell.

Usage:
  blueprint new [flags] <name>

The project is a clone of this checkout's shell — backend/cmd, backend/internal,
backend/migrations, frontend, scripts, compose and CI — with the Go module path
and the operational identity (database credentials, release paths, systemd
units, package names) rewritten to the new project. The kit modules under
backend/kit are NOT copied: backend/go.mod requires them and replaces them with
the kit tree of this checkout.

Flags:
  -from <dir>     Blueprint checkout to clone (default: discovered from the
                  working directory)
  -dir <dir>      directory to create (default: <working directory>/<name>)
  -module <path>  Go module path of the generated backend
                  (default: <owner>/<name>/backend, owner taken from this
                  checkout's module path)
  -force          allow scaffolding into a non-empty directory

Example:
  blueprint new -dir /tmp/acme-shop acme-shop
`

// errUsage marks a malformed invocation: the caller prints usageText.
var errUsage = errors.New("usage")

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		if errors.Is(err, errUsage) {
			fmt.Fprint(os.Stderr, usageText)
			os.Exit(2)
		}
		fmt.Fprintf(os.Stderr, "blueprint: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	switch args[0] {
	case "new":
		return newProject(args[1:], out)
	case "help", "-h", "--help":
		_, err := io.WriteString(out, usageText)
		return err
	default:
		return fmt.Errorf("%w: unknown command %q", errUsage, args[0])
	}
}

// nameRE keeps the project name usable everywhere the identity token lands: a
// directory, a Postgres role, a systemd unit, an npm package.
var nameRE = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

func newProject(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("new", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	from := flags.String("from", "", "blueprint checkout to clone")
	dir := flags.String("dir", "", "directory to create")
	module := flags.String("module", "", "go module path of the generated backend")
	force := flags.Bool("force", false, "allow a non-empty target directory")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	rest := flags.Args()
	if len(rest) != 1 {
		return fmt.Errorf("%w: new takes exactly one project name", errUsage)
	}
	name := rest[0]
	if len(name) > 40 || !nameRE.MatchString(name) {
		return fmt.Errorf("invalid project name %q: lowercase letters, digits and single dashes, up to 40 characters", name)
	}

	src, err := sourceRoot(*from)
	if err != nil {
		return err
	}
	shellModule, kits, err := parseShellGoMod(filepath.Join(src, "backend", "go.mod"))
	if err != nil {
		return err
	}
	if len(kits) == 0 {
		return fmt.Errorf("%s requires no kit module: nothing to import", src)
	}
	target, err := targetDir(*dir, name)
	if err != nil {
		return err
	}
	if err := prepareTarget(target, *force); err != nil {
		return err
	}

	opts := scaffoldOptions{
		src:          src,
		dst:          target,
		shellModule:  shellModule,
		module:       orDefault(*module, defaultModule(shellModule, name)),
		identityFrom: path.Base(path.Dir(shellModule)),
		identity:     strings.ReplaceAll(name, "-", "_"),
		kits:         kits,
	}
	copied, err := scaffold(opts)
	if err != nil {
		return err
	}

	summary := fmt.Sprintf("scaffolded %s (%d files)\n\n"+
		"  module  %s\n"+
		"  kits    required and replaced with %s\n\n"+
		"Next:\n"+
		"  cd %s/backend && go build ./...\n"+
		"  cd %s && docker compose up -d --build\n",
		target, copied, opts.module, filepath.Join(src, "backend", "kit"), target, target)
	if _, err := io.WriteString(out, summary); err != nil {
		return err
	}
	return nil
}

// sourceRoot resolves the checkout to clone: an explicit -from, else the nearest
// ancestor of the working directory that is a Blueprint checkout.
func sourceRoot(from string) (string, error) {
	if from != "" {
		abs, err := filepath.Abs(from)
		if err != nil {
			return "", err
		}
		if err := checkCheckout(abs); err != nil {
			return "", err
		}
		return abs, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for dir := cwd; ; {
		if checkCheckout(dir) == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no Blueprint checkout found above %s (pass -from)", cwd)
		}
		dir = parent
	}
}

// checkCheckout accepts anything that carries the shell module and the kit tree
// it imports; a tarball checkout without the workspace file is a valid source.
func checkCheckout(dir string) error {
	for _, rel := range []string{filepath.Join("backend", "go.mod"), filepath.Join("backend", "kit")} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			return fmt.Errorf("%s is not a Blueprint checkout: %s is missing", dir, rel)
		}
	}
	return nil
}

func targetDir(dir, name string) (string, error) {
	if dir == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		return filepath.Join(cwd, name), nil
	}
	return filepath.Abs(dir)
}

func prepareTarget(dir string, force bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return os.MkdirAll(dir, 0o755)
		}
		return err
	}
	if len(entries) > 0 && !force {
		return fmt.Errorf("%s is not empty (pass -force to scaffold into it)", dir)
	}
	return nil
}

// defaultModule maps github.com/afa/blueprint/backend to
// github.com/afa/<name>/backend: the shell repository name is swapped for the
// project name and the /backend suffix is kept.
func defaultModule(shellModule, name string) string {
	owner := path.Dir(path.Dir(shellModule))
	if owner == "." || owner == "/" {
		return name + "/backend"
	}
	return owner + "/" + name + "/backend"
}

func orDefault(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}
