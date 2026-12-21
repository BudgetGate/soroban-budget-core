package main

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// neutralizeCSVFormula prefixes leading spreadsheet formula characters (=, +, -, @) with a single
// quote so fixture names cannot execute formulas when opened in spreadsheet software.
func neutralizeCSVFormula(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@':
		return "'" + s
	default:
		return s
	}
}

// formatReportCSV renders results as a CSV table with header:
// function,metric,baseline,new,delta,change_pct,cap_pct,status.
func formatReportCSV(results []DiffResult) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write([]string{"function", "metric", "baseline", "new", "delta", "change_pct", "cap_pct", "status"}); err != nil {
		return nil, err
	}
	for _, res := range results {
		fn := neutralizeCSVFormula(res.FunctionName)
		status := diffStatus(res, true)
		var baseStr, newStr, deltaStr, pctStr, capStr string
		switch {
		case res.Removed, res.Failed, res.Unavailable:
			// Unknown values stay empty cells, never 0.
		case res.Added:
			newStr = strconv.FormatInt(res.NewValue, 10)
			if res.HasCap {
				capStr = fmt.Sprintf("%.2f", res.AbsoluteCapPct)
			}
		default:
			baseStr = strconv.FormatInt(res.BaselineValue, 10)
			newStr = strconv.FormatInt(res.NewValue, 10)
			deltaStr = strconv.FormatInt(res.Delta, 10)
			if !res.RiseFromZero {
				pctStr = fmt.Sprintf("%.2f", res.DeltaPct)
			}
			if res.HasCap {
				capStr = fmt.Sprintf("%.2f", res.AbsoluteCapPct)
			}
		}
		if err := w.Write([]string{
			fn,
			strings.TrimSpace(res.Metric),
			baseStr,
			newStr,
			deltaStr,
			pctStr,
			capStr,
			status,
		}); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeReportCSV(path string, results []DiffResult) error {
	data, err := formatReportCSV(results)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}
