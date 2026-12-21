package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// A function is matched with the baseline by name. Its fixture_id is copied unchanged from the
// fixture entry that measured it, so nothing about the call changes it: not the contract, the
// arguments, the source account or the xdr. Only editing fixture_id in the fixture does. When the
// same name carries another fixture_id, whoever wrote the fixture says it is another call, and the
// cost change may come from that call and not from the contract. Rebuilding a fixture is
// legitimate, so this is a warning and never changes the comparison or the exit code.

// fixtureIDChange is a function found in both snapshots with two different non-empty fixture_ids.
type fixtureIDChange struct {
	Name, Baseline, New string
}

// fixtureIDListLimit is how many changes are listed one by one; more, as after every fixture was
// rebuilt, get one summary.
const fixtureIDListLimit = 5

// fixtureIDChanges returns the functions whose fixture_id differs between the baseline and the
// new snapshot, by name. A function without a fixture_id on either side is left out. Names are
// unique in both snapshots by the time this runs.
func fixtureIDChanges(baseline, newSnapshot *Snapshot) []fixtureIDChange {
	base := make(map[string]string, len(baseline.Functions))
	for _, fn := range baseline.Functions {
		base[fn.Name] = fn.FixtureID
	}
	var changes []fixtureIDChange
	for _, fn := range newSnapshot.Functions {
		old, ok := base[fn.Name]
		if ok && old != "" && fn.FixtureID != "" && old != fn.FixtureID {
			changes = append(changes, fixtureIDChange{Name: fn.Name, Baseline: old, New: fn.FixtureID})
		}
	}
	slices.SortFunc(changes, func(a, b fixtureIDChange) int { return strings.Compare(a.Name, b.Name) })
	return changes
}

const fixtureIDAdvice = "check that the new call is the intended one, then update the baseline"

// fixtureIDWarnings returns the stderr lines for the changes: one per function, or one summary
// when there are more than fixtureIDListLimit.
func fixtureIDWarnings(changes []fixtureIDChange) []string {
	if len(changes) == 0 {
		return nil
	}
	if len(changes) > fixtureIDListLimit {
		return []string{fmt.Sprintf("Warning: %d functions have a different fixture_id than in the baseline (%s), so their costs may come from different calls; if the fixture was rebuilt, %s.",
			len(changes), fixtureIDNames(changes, strconv.Quote), fixtureIDAdvice)}
	}
	lines := make([]string, len(changes))
	for i, c := range changes {
		lines[i] = fmt.Sprintf("Warning: function %s has fixture_id %s in the baseline and %s in the new snapshot, so its cost may come from a different call; %s.",
			strconv.Quote(c.Name), strconv.Quote(c.Baseline), strconv.Quote(c.New), fixtureIDAdvice)
	}
	return lines
}

// fixtureIDNote returns the report's note on the changes, for readers who only see the report,
// or "" when there are none.
func fixtureIDNote(changes []fixtureIDChange) string {
	if len(changes) == 0 {
		return ""
	}
	code := func(s string) string { return "`" + strings.ReplaceAll(escapeCell(s), "`", "'") + "`" }
	if len(changes) > fixtureIDListLimit {
		return fmt.Sprintf("%d functions have a different `fixture_id` than in the baseline (%s), so their costs may come from different calls, not from the contract. If the fixture was rebuilt, %s.",
			len(changes), fixtureIDNames(changes, code), fixtureIDAdvice)
	}
	parts := make([]string, len(changes))
	for i, c := range changes {
		parts[i] = fmt.Sprintf("%s (%s in the baseline, %s now)", code(c.Name), code(c.Baseline), code(c.New))
	}
	return fmt.Sprintf("A different `fixture_id` than in the baseline: %s. The cost change may come from a different call, not from the contract; %s.",
		strings.Join(parts, ", "), fixtureIDAdvice)
}

// fixtureIDNames lists the first three names, then how many more there are.
func fixtureIDNames(changes []fixtureIDChange, quote func(string) string) string {
	names := make([]string, 0, 3)
	for _, c := range changes[:min(3, len(changes))] {
		names = append(names, quote(c.Name))
	}
	list := strings.Join(names, ", ")
	if more := len(changes) - len(names); more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return list
}
