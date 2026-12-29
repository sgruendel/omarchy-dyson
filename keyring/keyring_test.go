package keyring

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fake puts a secret-tool in PATH that runs script, so the real keyring is
// never touched.
func fake(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secret-tool"), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("LOG", filepath.Join(dir, "log"))
	return filepath.Join(dir, "log")
}

func TestLookup(t *testing.T) {
	for name, test := range map[string]struct {
		script, password string
		notFound, fails  bool
	}{
		"found":          {script: `[ "$*" = "lookup application omarchy-dyson serial S" ] && echo "se cret=="`, password: "se cret=="},
		"no match":       {script: "exit 1", notFound: true},
		"empty password": {script: "echo", notFound: true},
		"no keyring":     {script: "echo 'Cannot autolaunch D-Bus' >&2; exit 1", fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			fake(t, test.script)
			password, err := Lookup(t.Context(), "S")
			if password != test.password || errors.Is(err, ErrNotFound) != test.notFound || (err != nil) != (test.notFound || test.fails) {
				t.Fatalf("Lookup = %q, %v", password, err)
			}
		})
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := Lookup(t.Context(), "S"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("missing secret-tool = %v", err)
	}
}

func TestStore(t *testing.T) {
	log := fake(t, `{ echo "$*"; read -r input; echo "$input"; } > "$LOG"`)
	if err := Store(t.Context(), "S", "secret"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	// Anyone on the computer can read a process's arguments.
	arguments, input, _ := strings.Cut(string(data), "\n")
	if input != "secret\n" || strings.Contains(arguments, "secret") || !strings.HasSuffix(arguments, "application omarchy-dyson serial S") {
		t.Fatalf("arguments %q, input %q", arguments, input)
	}
	fake(t, "echo locked >&2; exit 1")
	if err := Store(t.Context(), "S", "secret"); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("err = %v", err)
	}
}
