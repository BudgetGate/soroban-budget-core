package main

import (
	"fmt"
	"strings"
)

// metricExplanation is what --explain prints for one metric: what it counts, what commonly raises
// it, and where the definitions are documented (#114). It gives general causes only and never
// claims to know what is wrong in the user's contract.
type metricExplanation struct {
	Counts string
	Raises string
	Docs   string
}

// metricExplanations are checked against SCHEMA.md (metric definitions) and the Stellar resource
// limits guide at https://developers.stellar.org/docs/build/guides/fees/resource-limits
// (checked 2026-12-21, protocol 30).
var metricExplanations = map[string]metricExplanation{
	"CPUInstructions": {
		Counts: "The CPU instructions the Soroban host executed for this call, measured by simulation.",
		Raises: "More loop iterations, larger collections, extra cross-contract calls or host functions, and more serialization work.",
		Docs:   "https://budgetgate.github.io/docs/core/",
	},
	"ReadBytes": {
		Counts: "The disk read bytes the call declares. Since protocol 23 this does not include reads of live contract storage; it covers classic and archived entries.",
		Raises: "Reading more ledger entries, or larger classic entries such as account and trustline records; restoring archived entries.",
		Docs:   "https://developers.stellar.org/docs/build/guides/fees/resource-limits",
	},
	"WriteBytes": {
		Counts: "The bytes written to ledger entries the call creates or updates.",
		Raises: "Writing larger values, updating more ledger entries, or creating many small entries.",
		Docs:   "https://developers.stellar.org/docs/build/guides/fees/resource-limits",
	},
	"ReadEntries": {
		Counts: "The ledger entries in the call's footprint, both read-only and read-write.",
		Raises: "Touching more accounts, trustlines, contract data keys or contract instances.",
		Docs:   "https://developers.stellar.org/docs/build/guides/fees/resource-limits",
	},
	"WriteEntries": {
		Counts: "The ledger entries the call creates or updates.",
		Raises: "Writing more storage keys, or bumping and extending more entries.",
		Docs:   "https://developers.stellar.org/docs/build/guides/fees/resource-limits",
	},
}

// FormatExplanations renders the --explain section: only metrics that regressed or had a cap
// warning, in the fixed metric order. It returns "" when there is nothing to explain.
func FormatExplanations(results []DiffResult) string {
	needed := map[string]bool{}
	for _, r := range results {
		if r.Regression || r.CapWarning {
			needed[r.Metric] = true
		}
	}
	var b strings.Builder
	for _, metric := range limitMetrics {
		if !needed[metric] {
			continue
		}
		e, ok := metricExplanations[metric]
		if !ok {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("\n### What the flagged metrics mean\n\n")
		}
		fmt.Fprintf(&b, "**%s**\n", metric)
		fmt.Fprintf(&b, "- What it counts: %s\n", e.Counts)
		fmt.Fprintf(&b, "- What commonly raises it: %s\n", e.Raises)
		fmt.Fprintf(&b, "- Docs: %s\n\n", e.Docs)
	}
	return strings.TrimRight(b.String(), "\n")
}
