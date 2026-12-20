package main

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// filterFixtures returns the fixture calls selected by --only and --skip. A call is kept when it
// matches at least one --only pattern (or there is none) and no --skip pattern. Every pattern
// must match at least one fixture call, and the selection must not be empty, so a typo cannot
// silently turn a run into a partial one or an empty one.
func filterFixtures(fixtures []FixtureEntry, only, skip []string) ([]FixtureEntry, error) {
	if len(only) == 0 && len(skip) == 0 {
		return fixtures, nil
	}
	names := make([]string, len(fixtures))
	for i, f := range fixtures {
		names[i] = f.Name
	}
	if err := validateFilterPatterns("--only", only, names); err != nil {
		return nil, err
	}
	if err := validateFilterPatterns("--skip", skip, names); err != nil {
		return nil, err
	}
	selected := make([]FixtureEntry, 0, len(fixtures))
	for _, f := range fixtures {
		if len(only) > 0 && !matchesAnyFilter(only, f.Name) {
			continue
		}
		if matchesAnyFilter(skip, f.Name) {
			continue
		}
		selected = append(selected, f)
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("--only and --skip select no fixture calls; nothing was measured (the fixture has %s)", quotedList(names))
	}
	return selected, nil
}

func validateFilterPatterns(flagName string, patterns, names []string) error {
	for _, pattern := range patterns {
		if slices.Contains(names, pattern) {
			continue // an exact name works even if it contains pattern characters
		}
		if _, err := filterMatch(pattern, ""); err != nil {
			return fmt.Errorf("invalid %s pattern %q: %v", flagName, pattern, err)
		}
		matched := false
		for _, name := range names {
			if ok, _ := filterMatch(pattern, name); ok {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("%s pattern %q matches no fixture call (the fixture has %s)", flagName, pattern, quotedList(names))
		}
	}
	return nil
}

func matchesAnyFilter(patterns []string, name string) bool {
	for _, pattern := range patterns {
		if pattern == name {
			return true
		}
		if ok, err := filterMatch(pattern, name); err == nil && ok {
			return true
		}
	}
	return false
}

// filterMatch uses path.Match syntax, but unlike a path a function name has no separator, so
// slash is an ordinary character and * and ? match across it.
func filterMatch(pattern, name string) (bool, error) {
	const slashStandIn = "\x00"
	p := strings.ReplaceAll(pattern, "/", slashStandIn)
	n := strings.ReplaceAll(name, "/", slashStandIn)
	return path.Match(p, n)
}

// filterFunctions applies the same name filters to the baseline functions, preserving order,
// so a skipped or unselected call is not reported as removed. A baseline function that passes
// the filters but is absent from the fixture is still reported as removed.
func filterFunctions(funcs []FunctionCost, only, skip []string) []FunctionCost {
	if len(only) == 0 && len(skip) == 0 {
		return funcs
	}
	kept := make([]FunctionCost, 0, len(funcs))
	for _, fn := range funcs {
		if len(only) > 0 && !matchesAnyFilter(only, fn.Name) {
			continue
		}
		if matchesAnyFilter(skip, fn.Name) {
			continue
		}
		kept = append(kept, fn)
	}
	return kept
}
