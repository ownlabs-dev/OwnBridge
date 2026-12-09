// Command ownbridge is OwnBridge: one process that lets AI programs work
// with existing mail, calendar and contact accounts through MCP.
//
//	ownbridge serve                         run the server
//	ownbridge version                       print the version
//	ownbridge admin reset-password <email>  set a new password for a user
package main

import (
	"fmt"
	"io"
	"log/slog"
	"os"
)

// version is set at build time (-ldflags "-X main.version=...").
var version = "dev"

const usage = `usage:
  ownbridge serve [flags]                       run the server (web interface, API, MCP endpoints)
  ownbridge version                             print the version
  ownbridge admin reset-password [-data DIR] <email>
                                                set a new password for a user (printed once)

Run "ownbridge <command> -h" for the flags of a command. Every flag can also
be set in the environment as OWNBRIDGE_<NAME> (for example
OWNBRIDGE_DATA=/data or OWNBRIDGE_PUBLIC_URL=https://bridge.example.com); a
flag on the command line wins.
`

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "ownbridge:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return fmt.Errorf("no command given")
	}
	switch args[0] {
	case "serve":
		return runServe(args[1:], stderr)
	case "version", "-version", "--version":
		fmt.Fprintln(stdout, "ownbridge", version)
		return nil
	case "admin":
		return runAdmin(args[1:], stdout, stderr)
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return nil
	}
	fmt.Fprint(stderr, usage)
	return fmt.Errorf("unknown command %q", args[0])
}
