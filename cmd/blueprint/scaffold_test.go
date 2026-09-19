package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testAnchor = "      - go_mod_cache:/go/pkg/mod"

// mirrorCompose writes a compose file with one go_mod_cache anchor per service
// that runs the generated backend module, matching the shell layout.
func mirrorCompose(t *testing.T, body string) string {
	t.Helper()
	dst := t.TempDir()
	if err := os.WriteFile(filepath.Join(dst, "docker-compose.yml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dst
}

func serviceBlock(name string) string {
	return "  " + name + ":\n" +
		"    volumes:\n" +
		"      - ./backend:/app\n" +
		testAnchor + "\n"
}

func TestAddKitMountMountsEveryService(t *testing.T) {
	dst := mirrorCompose(t, serviceBlock("backend")+serviceBlock("worker")+serviceBlock("telegram-emulator"))
	src := filepath.Join(t.TempDir(), "checkout")

	if err := addKitMount(scaffoldOptions{src: src, dst: dst}); err != nil {
		t.Fatalf("addKitMount: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dst, "docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	mount := "- " + filepath.Join(src, "backend", "kit") + ":" + filepath.Join(src, "backend", "kit") + ":ro"
	if got := strings.Count(string(data), mount); got != 3 {
		t.Fatalf("kit mount appears %d times, want one per service (3)\n%s", got, data)
	}
	if got := strings.Count(string(data), testAnchor); got != 3 {
		t.Fatalf("anchor lines %d, want 3 preserved\n%s", got, data)
	}
}

func TestAddKitMountFailsLoudlyWhenAnchorAbsent(t *testing.T) {
	dst := mirrorCompose(t, "  backend:\n    volumes:\n      - ./backend:/app\n")
	err := addKitMount(scaffoldOptions{src: t.TempDir(), dst: dst})
	if err == nil {
		t.Fatal("addKitMount returned nil for a compose file without the anchor; want an error")
	}
	if !strings.Contains(err.Error(), "go_mod_cache:/go/pkg/mod") {
		t.Fatalf("error does not name the missing anchor: %v", err)
	}
	t.Logf("anchor absent -> %v", err)
}
