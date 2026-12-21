// Command validate-fixture checks fixture JSON files against schema/fixture.schema.json and the
// unique-name rule that JSON Schema cannot express. It names the entry and field that is wrong.
//
//	go run ./cmd/validate-fixture testdata/fixture.json
//	go run ./cmd/validate-fixture testdata/counter/fixture_v1.json testdata/counter/fixture_v2.json
//
// The exit code is 0 when every fixture is valid, 1 when one is invalid, 2 when a file or the
// schema cannot be read or the options are wrong.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/budgetgate/soroban-budget-core/internal/fixtureschema"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("validate-fixture", flag.ContinueOnError)
	schemaPath := fs.String("schema", "schema/fixture.schema.json", "Path to the fixture JSON Schema.")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "Usage: validate-fixture [--schema file] <fixture.json> [more files...]")
		return 2
	}
	schemaJSON, err := os.ReadFile(*schemaPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading schema %s: %v\n", *schemaPath, err)
		return 2
	}
	invalid := false
	for _, path := range fs.Args() {
		data, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error reading %s: %v\n", path, err)
			return 2
		}
		errs := fixtureschema.ValidateFixture(schemaJSON, data)
		if len(errs) == 0 {
			fmt.Printf("%s: valid\n", path)
			continue
		}
		invalid = true
		for _, e := range errs {
			fmt.Fprintf(os.Stderr, "%s: %s\n", path, e)
		}
	}
	if invalid {
		return 1
	}
	return 0
}
