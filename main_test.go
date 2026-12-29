package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandLine(t *testing.T) {
	// Neither the state nor the keyring of whoever runs this is read: without
	// device.json, no command gets that far.
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	runWith := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := run(args, io.NopCloser(strings.NewReader("")), &out)
		return out.String(), err
	}
	out, err := runWith()
	if err != nil || !strings.Contains(out, `"type":"snapshot"`) || !strings.Contains(out, `"type":"history"`) {
		t.Errorf("serving = %q, %v", out, err)
	}
	if out, err := runWith("version"); err != nil || !strings.Contains(string(pluginManifest), `"version": "`+strings.TrimSpace(out)+`"`) {
		t.Errorf("version = %q, %v", out, err)
	}
	if _, err := runWith("status"); !errors.Is(err, errSetup) {
		t.Errorf("status = %v", err)
	}
	if _, err := runWith("login", "-host", "purifier.example"); err == nil || !strings.Contains(err.Error(), "IP address") {
		t.Errorf("login = %v", err)
	}
	if _, err := runWith("explode"); err == nil || !strings.Contains(err.Error(), "explode") {
		t.Errorf("unknown command = %v", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "device.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runWith("-state-dir", dir, "status"); !errors.Is(err, errSetup) || err.Error() == errSetup.Error() {
		t.Errorf("damaged device.json = %v", err)
	}
}
