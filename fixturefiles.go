package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// expandFixtureArgs turns the --fixture values into the files to read. A value with a glob
// character (* ? [) is matched with filepath.Glob, sorted, and must match at least one file; any
// other value, and - for standard input, is used as given. A file named twice is read once, at
// its first place, so the call order is the order of the flags.
func expandFixtureArgs(args []string) ([]string, error) {
	var files []string
	for _, arg := range args {
		matches := []string{arg}
		if arg != "-" && strings.ContainsAny(arg, "*?[") {
			var err error
			if matches, err = filepath.Glob(arg); err != nil {
				return nil, fmt.Errorf("--fixture pattern %s is not valid: %w", arg, err)
			}
			if len(matches) == 0 {
				return nil, fmt.Errorf("--fixture pattern %s matched no files", arg)
			}
			slices.Sort(matches)
		}
		for _, m := range matches {
			if !slices.Contains(files, m) {
				files = append(files, m)
			}
		}
	}
	return files, nil
}

// readFixtureFiles reads and joins the fixture entries of every file, in order. A name that is in
// two files is an error naming both, since the baseline is matched by name; repeats inside one
// file are left to validateFixtures.
func readFixtureFiles(files []string, stdin io.Reader, stderr io.Writer) ([]FixtureEntry, error) {
	var all []FixtureEntry
	from := map[string]string{}
	for _, path := range files {
		var r io.Reader
		if path == "-" {
			data, err := readStandardInput("fixture", stdin, stderr)
			if err != nil {
				return nil, fmt.Errorf("error reading fixture from standard input: %w", err)
			}
			r = bytes.NewReader(data)
		} else {
			f, err := os.Open(path)
			if err != nil {
				return nil, fmt.Errorf("error opening fixture: %w", err)
			}
			defer f.Close()
			r = f
		}
		var entries []FixtureEntry
		if err := decodeJSONStrict(r, &entries); err != nil {
			if len(files) > 1 {
				return nil, fmt.Errorf("error decoding fixture JSON in %s: %w", path, err)
			}
			return nil, fmt.Errorf("error decoding fixture JSON: %w", err)
		}
		fileNames := map[string]bool{}
		for _, e := range entries {
			if first, ok := from[e.Name]; ok && !fileNames[e.Name] {
				return nil, fmt.Errorf("fixture entry %s is in both %s and %s; each name must be unique, since the baseline is matched by name", strconv.Quote(e.Name), first, path)
			}
			fileNames[e.Name] = true
		}
		for _, e := range entries {
			if _, ok := from[e.Name]; !ok {
				from[e.Name] = path
			}
		}
		all = append(all, entries...)
	}
	return all, nil
}

// fixtureHintArg is the --fixture part of a suggested command for these files, or "-" when one
// came from standard input, which refreshCommand then leaves out.
func fixtureHintArg(files []string) string {
	if slices.Contains(files, "-") {
		return "-"
	}
	return strings.Join(files, " --fixture ")
}
