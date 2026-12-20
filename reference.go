package main

import (
	"fmt"
	"strings"
)

// formatReferenceSection is the report section that compares the new snapshot with an older
// reference snapshot (--reference), so growth spread over many small steps shows. It names the
// reference's commit and measurement time, and lists the functions the reference does not have.
func formatReferenceSection(ref *Snapshot, results []DiffResult, full, ascii bool) string {
	var b strings.Builder
	commit, measured := "commit not recorded", "measured not recorded"
	if ref.CommitSHA != "" {
		commit = "commit " + escapeCell(ref.CommitSHA)
	}
	if ref.GeneratedAt != "" {
		measured = "measured " + escapeCell(ref.GeneratedAt)
	}
	fmt.Fprintf(&b, "\n### Change since the reference\n\n**Reference:** %s, %s (%s)\n\n", commit, measured, functionCount(len(ref.Functions)))
	b.WriteString(formatDiffs(results, full, ascii))
	var missing []string
	seen := map[string]bool{}
	for _, d := range results {
		if d.Added && !seen[d.FunctionName] {
			seen[d.FunctionName] = true
			missing = append(missing, escapeCell(d.FunctionName))
		}
	}
	if len(missing) > 0 {
		fmt.Fprintf(&b, "\nNot in the reference: %s.\n", strings.Join(missing, ", "))
	}
	return b.String()
}
