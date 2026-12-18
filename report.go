package main

import (
	"encoding/json"
	"fmt"
	"io"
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
