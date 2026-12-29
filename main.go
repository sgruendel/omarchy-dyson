package main

import (
	"context"
	"flag"
	"fmt"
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
`

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	stateRoot := os.Getenv("XDG_STATE_HOME")
	if stateRoot == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		stateRoot = filepath.Join(home, ".local", "state")
	}
	dir := flag.String("state-dir", filepath.Join(stateRoot, "sgruendel.dyson"), "directory for private state")
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()
	a, err := newApp(*dir, os.Stderr)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	switch flag.Arg(0) {
	case "":
		return a.Run(ctx, os.Stdin, os.Stdout)
	case "login":
		flags := flag.NewFlagSet("login", flag.ExitOnError)
		host := flags.String("host", "", "the purifier's IP address, if it cannot be found by itself")
		_ = flags.Parse(flag.Args()[1:]) // Exits on error.
		// Let Ctrl-C end a prompt; reads from the terminal ignore ctx.
		cancel()
		return login(context.Background(), a, *host)
	case "status":
		return printStatus(ctx, a, os.Stdout)
	}
	flag.Usage()
	return fmt.Errorf("unknown command %q", flag.Arg(0))
}
