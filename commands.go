package main

import (
	"io"
)

// subcommand handles one word command ("budget-core show file.json"). Word commands are
// dispatched before flag parsing, so their options do not appear in the main help groups.
type subcommand func(args []string, stdin io.Reader, stdout, stderr io.Writer) int

// subcommands maps each word command to its handler.
var subcommands = map[string]subcommand{
	"show":    runShow,
	"migrate": runMigrate,
	"inspect": runInspect,
}

// runSubcommand runs a word command when args starts with one. handled is false when args does
// not name a word command, so the normal flag parsing runs.
func runSubcommand(args []string, stdin io.Reader, stdout, stderr io.Writer) (code int, handled bool) {
	if len(args) == 0 {
		return 0, false
	}
	cmd, ok := subcommands[args[0]]
	if !ok {
		return 0, false
	}
	return cmd(args[1:], stdin, stdout, stderr), true
}

// subcommandHelp is the list of word commands shown by --help.
const subcommandHelp = `Commands:
  show <snapshot.json> [--sort name|metric]
      Print a snapshot's metadata and one row per function, offline.
  migrate <file> --output <file>
      Upgrade a 1.0 snapshot or a history file to the current schema (2.0).
  inspect <fixture.json>
      Decode a fixture into readable calls, offline.`
