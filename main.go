package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

const usage = `Usage: omarchy-dyson [-state-dir dir] [command]

Without a command it serves the widget over stdin and stdout.

Commands:
  login [-host ip]  read the local password from MyDyson once and save it
  status            connect, print the purifier's state and exit
  version           print the version
`

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, in io.ReadCloser, out io.Writer) error {
	stateRoot := os.Getenv("XDG_STATE_HOME")
	if stateRoot == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		stateRoot = filepath.Join(home, ".local", "state")
	}
	flags := flag.NewFlagSet("omarchy-dyson", flag.ExitOnError)
	dir := flags.String("state-dir", filepath.Join(stateRoot, "sgruendel.dyson"), "directory for private state")
	flags.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	_ = flags.Parse(args) // Exits on error.
	a, err := newApp(*dir, os.Stderr)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	switch flags.Arg(0) {
	case "":
		return a.Run(ctx, in, out)
	case "login":
		loginFlags := flag.NewFlagSet("login", flag.ExitOnError)
		host := loginFlags.String("host", "", "the purifier's IP address, if it cannot be found by itself")
		_ = loginFlags.Parse(flags.Args()[1:]) // Exits on error.
		// Let Ctrl-C end a prompt; reads from the terminal ignore ctx.
		cancel()
		return login(context.Background(), a, *host)
	case "status":
		return printStatus(ctx, a, out)
	case "version":
		_, err := fmt.Fprintln(out, a.version)
		return err
	}
	flags.Usage()
	return fmt.Errorf("unknown command %q", flags.Arg(0))
}
