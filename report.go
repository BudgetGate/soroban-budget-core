package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

// ReportSchemaVersion is the version of the --output-report-json format. See SCHEMA.md.
const ReportSchemaVersion = "1.0"

// Report is the machine-readable diff written by --output-report-json.
type Report struct {
	SchemaVersion   string      `json:"schema_version"`
	Network         string      `json:"network"`
	ProtocolVersion int         `json:"protocol_version"`
	CapsLedger      int64       `json:"caps_ledger"`
	GeneratedAt     string      `json:"generated_at"`
	Rows            []ReportRow `json:"rows"`
}

// ReportRow mirrors one DiffResult. A null value means "not known", never zero.
type ReportRow struct {
	Function    string   `json:"function"`
	Metric      string   `json:"metric"`
	Baseline    *int64   `json:"baseline"`
	New         *int64   `json:"new"`
	Delta       *int64   `json:"delta"`
	DeltaPct    *float64 `json:"delta_pct"`
	CapPct      *float64 `json:"cap_pct"`
	Regression  bool     `json:"regression"`
	CapWarning  bool     `json:"cap_warning"`
	Unavailable bool     `json:"unavailable"`
	Added       bool     `json:"added"`
	Removed     bool     `json:"removed"`
}

// buildReport turns the comparison results and their provenance into the report structure.
func buildReport(newSnapshot *Snapshot, caps NetworkCaps, results []DiffResult, generatedAt time.Time) Report {
	rows := make([]ReportRow, 0, len(results))
	for _, r := range results {
		row := ReportRow{
			Function:    r.FunctionName,
			Metric:      r.Metric,
			Regression:  r.Regression,
			CapWarning:  r.CapWarning,
			Unavailable: r.Unavailable,
			Added:       r.Added,
			Removed:     r.Removed,
		}
		if r.HasCap {
			pct := r.AbsoluteCapPct
			row.CapPct = &pct
		}
		switch {
		case r.Removed || r.Unavailable:
			// No values to report; every numeric field stays null.
		case r.Added:
			v := r.NewValue
			row.New = &v
		default:
			base, cur, delta := r.BaselineValue, r.NewValue, r.Delta
			row.Baseline, row.New, row.Delta = &base, &cur, &delta
			if !r.RiseFromZero {
				pct := r.DeltaPct
				row.DeltaPct = &pct
			}
		}
		rows = append(rows, row)
	}
	return Report{
		SchemaVersion:   ReportSchemaVersion,
		Network:         newSnapshot.Network,
		ProtocolVersion: caps.ProtocolVersion,
		CapsLedger:      caps.Ledger,
		GeneratedAt:     generatedAt.UTC().Format(time.RFC3339),
		Rows:            rows,
	}
}

// writeReportJSON writes r as indented JSON, ending with a newline, atomically.
func writeReportJSON(path string, r Report) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("encode report: %w", err)
	}
	return writeFileAtomic(path, func(w io.Writer) error {
		_, err := w.Write(append(data, '\n'))
		return err
	})
}

// notRecorded is shown in the report header when a snapshot field is missing or predates metadata.
const notRecorded = "not recorded"

// reportTimeLayout is the fixed UTC format used for measured times in the report header.
const reportTimeLayout = "2006-01-02T15:04:05Z"

// timeGapWarning is how far apart two snapshots can be measured before the header says so.
const timeGapWarning = 7 * 24 * time.Hour

// snapshotReportTime returns the measured time in reportTimeLayout, or notRecorded.
func snapshotReportTime(s *Snapshot) string {
	if s == nil || s.GeneratedAt == "" {
		return notRecorded
	}
	t, err := time.Parse(time.RFC3339, s.GeneratedAt)
	if err != nil {
		return escapeCell(s.GeneratedAt)
	}
	return t.UTC().Format(reportTimeLayout)
}

// snapshotReportCommit returns the short commit, or notRecorded. "dynamic" is the placeholder
// older snapshots used when they had no commit.
func snapshotReportCommit(s *Snapshot) string {
	if s == nil || s.CommitSHA == "" || s.CommitSHA == "dynamic" {
		return notRecorded
	}
	// A dirty commit (--commit-sha auto) keeps its suffix, so the report does not show it as clean.
	if sha, ok := strings.CutSuffix(s.CommitSHA, dirtySuffix); ok {
		return escapeCell(shortCommit(sha) + dirtySuffix)
	}
	return escapeCell(shortCommit(s.CommitSHA))
}

// snapshotReportNetwork returns the network, or notRecorded. A snapshot without generated_at
// predates real metadata, so its network (often the placeholder "testnet") is not trusted.
func snapshotReportNetwork(s *Snapshot) string {
	if s == nil || s.GeneratedAt == "" || s.Network == "" {
		return notRecorded
	}
	return escapeCell(s.Network)
}

func functionCount(n int) string {
	if n == 1 {
		return "1 function"
	}
	return fmt.Sprintf("%d functions", n)
}

// FormatReportHeader describes what was compared with what: the baseline and new snapshot
// (short commit, network, measured time in UTC and function count), the core version and the
// protocol version. Missing metadata says "not recorded". It warns when the networks differ or
// the snapshots were measured far apart. An empty baseline is described as a first run.
func FormatReportHeader(baseline, newSnapshot *Snapshot, protocolVersion int) string {
	var b strings.Builder
	if baseline == nil || len(baseline.Functions) == 0 {
		b.WriteString("**Baseline:** no functions yet (first run)\n")
	} else {
		fmt.Fprintf(&b, "**Baseline:** commit %s, network %s, measured %s (%s)\n",
			snapshotReportCommit(baseline), snapshotReportNetwork(baseline), snapshotReportTime(baseline), functionCount(len(baseline.Functions)))
	}
	fmt.Fprintf(&b, "**New snapshot:** commit %s, network %s, measured %s (%s)\n",
		snapshotReportCommit(newSnapshot), snapshotReportNetwork(newSnapshot), snapshotReportTime(newSnapshot), functionCount(len(newSnapshot.Functions)))

	protocol := "not read"
	if protocolVersion > 0 {
		protocol = fmt.Sprintf("%d", protocolVersion)
	}
	fmt.Fprintf(&b, "**Core:** %s · protocol %s\n", escapeCell(currentVersion()), protocol)

	baseNet, newNet := snapshotReportNetwork(baseline), snapshotReportNetwork(newSnapshot)
	if baseline != nil && baseNet != notRecorded && newNet != notRecorded && baseNet != newNet {
		fmt.Fprintf(&b, "⚠️ **Network mismatch:** the baseline was measured on %s and the new snapshot on %s.\n", baseNet, newNet)
	}
	// A first run has nothing measured to be far apart from.
	baseTime, newTime := parseReportTime(baseline), parseReportTime(newSnapshot)
	if baseline != nil && len(baseline.Functions) > 0 && !baseTime.IsZero() && !newTime.IsZero() {
		gap := newTime.Sub(baseTime)
		if gap < 0 {
			gap = -gap
		}
		if gap > timeGapWarning {
			days := int(gap / (24 * time.Hour))
			unit := "days"
			if days == 1 {
				unit = "day"
			}
			fmt.Fprintf(&b, "⚠️ **Time gap:** the two snapshots were measured %d %s apart.\n", days, unit)
		}
	}
	return b.String()
}

// parseReportTime returns the snapshot's measured time, or the zero time when it is missing or
// unreadable.
func parseReportTime(s *Snapshot) time.Time {
	if s == nil || s.GeneratedAt == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s.GeneratedAt)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}
