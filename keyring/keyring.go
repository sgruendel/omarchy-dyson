// Package keyring keeps the purifier's local password in the desktop keyring
// through secret-tool, so it never lands in a file or in process arguments.
package keyring

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

const application = "omarchy-dyson"

// ErrNotFound means the keyring works but holds no password for the serial.
var ErrNotFound = errors.New("no local password in the keyring")

func Lookup(ctx context.Context, serial string) (string, error) {
	cmd := exec.CommandContext(ctx, "secret-tool", "lookup", "application", application, "serial", serial)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	password := strings.TrimRight(string(out), "\r\n")
	if err == nil && password != "" {
		return password, nil
	}
	// secret-tool exits with 1 and says nothing when there is no match.
	if exit, ok := errors.AsType[*exec.ExitError](err); err == nil || ok && exit.ExitCode() == 1 && stderr.Len() == 0 {
		return "", ErrNotFound
	}
	return "", fmt.Errorf("read keyring: %w", err)
}

func Store(ctx context.Context, serial, password string) error {
	cmd := exec.CommandContext(ctx, "secret-tool", "store", "--label=Dyson purifier local password",
		"application", application, "serial", serial)
	cmd.Stdin = strings.NewReader(password)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("save to keyring: %w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}
