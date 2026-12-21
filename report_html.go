package main

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
)

type htmlReportData struct {
	Title       string
	CommitSHA   string
	Network     string
	GeneratedAt string
	Rows        []htmlReportRow
	Reasons     string
	Limits      string
	CapsFooter  string
}

type htmlReportRow struct {
	Function string
	Metric   string
	Baseline string
	New      string
	Change   string
	CapPct   string
	Status   string
	RowClass string
}

var reportHTMLTemplate = template.Must(template.New("report").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>
  :root {
    --bg: #ffffff;
    --fg: #1f2328;
    --muted: #59636e;
    --border: #d0d7de;
    --surface: #f6f8fa;
    --bad-bg: #ffebe9;
    --warn-bg: #fff8c5;
    --good-bg: #dafbe1;
  }
  @media (prefers-color-scheme: dark) {
    :root {
      --bg: #0d1117;
      --fg: #e6edf3;
      --muted: #8b949e;
      --border: #30363d;
      --surface: #161b22;
      --bad-bg: #3d181a;
      --warn-bg: #3b2e00;
      --good-bg: #122d1b;
    }
  }
  body { font-family: system-ui, -apple-system, sans-serif; background: var(--bg); color: var(--fg); margin: 2rem auto; max-width: 1100px; padding: 0 1rem; line-height: 1.5; }
  h1 { margin-bottom: 0.25rem; }
  .meta { color: var(--muted); font-size: 0.9rem; margin-bottom: 1.5rem; }
  table { width: 100%; border-collapse: collapse; margin-bottom: 1.5rem; font-size: 0.92rem; }
  th, td { border: 1px solid var(--border); padding: 0.5rem 0.65rem; text-align: left; }
  th { background: var(--surface); }
  tr.regression { background: var(--bad-bg); }
  tr.warning { background: var(--warn-bg); }
  tr.improved { background: var(--good-bg); }
  pre { background: var(--surface); border: 1px solid var(--border); padding: 0.75rem; overflow-x: auto; white-space: pre-wrap; }
</style>
</head>
<body>
<h1>{{.Title}}</h1>
<div class="meta">
  {{if .Network}}Network: <strong>{{.Network}}</strong> &middot; {{end}}
  {{if .CommitSHA}}Commit: <code>{{.CommitSHA}}</code> &middot; {{end}}
  {{if .GeneratedAt}}Generated: <span>{{.GeneratedAt}}</span>{{end}}
</div>
<table>
  <thead>
    <tr>
      <th>Function</th>
      <th>Metric</th>
      <th>Baseline</th>
      <th>New</th>
      <th>Change</th>
      <th>% of Cap</th>
      <th>Status</th>
    </tr>
  </thead>
  <tbody>
    {{range .Rows}}
    <tr class="{{.RowClass}}">
      <td><code>{{.Function}}</code></td>
      <td>{{.Metric}}</td>
      <td>{{.Baseline}}</td>
      <td>{{.New}}</td>
      <td>{{.Change}}</td>
      <td>{{.CapPct}}</td>
      <td>{{.Status}}</td>
    </tr>
    {{end}}
  </tbody>
</table>
{{if .Reasons}}<pre>{{.Reasons}}</pre>{{end}}
{{if .CapsFooter}}<p class="meta">{{.CapsFooter}}</p>{{end}}
{{if .Limits}}<p class="meta">{{.Limits}}</p>{{end}}
</body>
</html>
`))

func formatReportHTML(newSnapshot *Snapshot, results []DiffResult, thresholds Thresholds, failOnCapWarning bool, capsFooter string) ([]byte, error) {
	rows := make([]htmlReportRow, 0, len(results))
	for _, res := range results {
		row := htmlReportRow{
			Function: res.FunctionName,
			Metric:   res.Metric,
			Status:   diffStatus(res, true),
		}
		if res.Regression || res.RemovalFailed {
			row.RowClass = "regression"
		} else if res.Warning || res.CapWarning {
			row.RowClass = "warning"
		} else if res.Improved {
			row.RowClass = "improved"
		}
		switch {
		case res.Removed, res.Failed, res.Unavailable:
			row.Baseline = "-"
			row.New = "-"
			row.Change = "-"
			row.CapPct = "-"
		case res.Added:
			row.Baseline = "-"
			row.New = formatCount(res.NewValue)
			row.Change = "-"
			if res.HasCap {
				row.CapPct = fmt.Sprintf("%.2f%%", res.AbsoluteCapPct)
			} else {
				row.CapPct = "-"
			}
		default:
			row.Baseline = formatCount(res.BaselineValue)
			row.New = formatCount(res.NewValue)
			if res.RiseFromZero {
				row.Change = "from 0"
			} else {
				row.Change = fmt.Sprintf("%+.2f%%", res.DeltaPct)
			}
			if res.HasCap {
				row.CapPct = fmt.Sprintf("%.2f%%", res.AbsoluteCapPct)
			} else {
				row.CapPct = "-"
			}
		}
		rows = append(rows, row)
	}

	data := htmlReportData{
		Title:       "Soroban Budget Gate Report",
		CommitSHA:   newSnapshot.CommitSHA,
		Network:     newSnapshot.Network,
		GeneratedAt: newSnapshot.GeneratedAt,
		Rows:        rows,
		Reasons:     FormatReasons(results, thresholds),
		Limits:      FormatLimits(thresholds, failOnCapWarning),
		CapsFooter:  capsFooter,
	}
	var buf bytes.Buffer
	if err := reportHTMLTemplate.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeReportHTML(path string, newSnapshot *Snapshot, results []DiffResult, thresholds Thresholds, failOnCapWarning bool, capsFooter string) error {
	data, err := formatReportHTML(newSnapshot, results, thresholds, failOnCapWarning, capsFooter)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}
