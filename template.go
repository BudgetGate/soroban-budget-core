package main

import (
	"bytes"
	"fmt"
	"os"
	"text/template"
)

// TemplateReport is the stable, documented data structure passed to --template files.
type TemplateReport struct {
	Baseline    TemplateSnapshot   `json:"baseline"`
	New         TemplateSnapshot   `json:"new"`
	NetworkCaps map[string]int64   `json:"network_caps"`
	Limits      TemplateLimits     `json:"limits"`
	Functions   []TemplateFunction `json:"functions"`
}

type TemplateSnapshot struct {
	Network     string `json:"network"`
	GeneratedAt string `json:"generated_at"`
	CommitSHA   string `json:"commit_sha"`
}

type TemplateLimits struct {
	MaxDeltaPct   float64 `json:"max_delta_pct"`
	CapWarningPct float64 `json:"cap_warning_pct"`
}

type TemplateFunction struct {
	Name    string           `json:"name"`
	Status  string           `json:"status"`
	Removed bool             `json:"removed"`
	Added   bool             `json:"added"`
	Metrics []TemplateMetric `json:"metrics"`
}

type TemplateMetric struct {
	Metric        string  `json:"metric"`
	BaselineValue int64   `json:"baseline_value"`
	NewValue      int64   `json:"new_value"`
	Delta         int64   `json:"delta"`
	ChangePct     float64 `json:"change_pct"`
	CapPct        float64 `json:"cap_pct"`
	HasCap        bool    `json:"has_cap"`
	Status        string  `json:"status"`
	Regression    bool    `json:"regression"`
	Warning       bool    `json:"warning"`
	Improved      bool    `json:"improved"`
	Unavailable   bool    `json:"unavailable"`
}

func buildTemplateReport(baseline, newSnapshot *Snapshot, thresholds Thresholds, results []DiffResult) TemplateReport {
	fnOrder := make([]string, 0)
	byName := make(map[string]*TemplateFunction)

	for _, r := range results {
		tf, ok := byName[r.FunctionName]
		if !ok {
			tf = &TemplateFunction{
				Name:    r.FunctionName,
				Status:  "ok",
				Removed: r.Removed,
				Added:   r.Added,
			}
			byName[r.FunctionName] = tf
			fnOrder = append(fnOrder, r.FunctionName)
		}
		if r.Removed {
			tf.Status = diffStatus(r, true)
			continue
		}
		status := diffStatus(r, true)
		if r.Regression {
			tf.Status = status
		} else if r.Warning && tf.Status == "ok" {
			tf.Status = status
		} else if r.Added && tf.Status == "ok" {
			tf.Status = status
		}
		tf.Metrics = append(tf.Metrics, TemplateMetric{
			Metric:        r.Metric,
			BaselineValue: r.BaselineValue,
			NewValue:      r.NewValue,
			Delta:         r.Delta,
			ChangePct:     r.DeltaPct,
			CapPct:        r.AbsoluteCapPct,
			HasCap:        r.HasCap,
			Status:        status,
			Regression:    r.Regression,
			Warning:       r.Warning,
			Improved:      r.Improved,
			Unavailable:   r.Unavailable,
		})
	}

	functions := make([]TemplateFunction, 0, len(fnOrder))
	for _, name := range fnOrder {
		functions = append(functions, *byName[name])
	}

	return TemplateReport{
		Baseline: TemplateSnapshot{
			Network:     snapshotNetwork(baseline),
			GeneratedAt: baseline.GeneratedAt,
			CommitSHA:   baseline.CommitSHA,
		},
		New: TemplateSnapshot{
			Network:     snapshotNetwork(newSnapshot),
			GeneratedAt: newSnapshot.GeneratedAt,
			CommitSHA:   newSnapshot.CommitSHA,
		},
		NetworkCaps: thresholds.NetworkCaps,
		Limits: TemplateLimits{
			MaxDeltaPct:   thresholds.MaxDeltaPct,
			CapWarningPct: thresholds.CapWarningPct,
		},
		Functions: functions,
	}
}

// renderReportTemplate executes a text/template file into a buffer first so
// any parse or execution error leaves stdout empty.
func renderReportTemplate(path string, report TemplateReport) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read template %s: %w", path, err)
	}
	funcs := template.FuncMap{
		"markdownEscape": escapeCell,
	}
	tmpl, err := template.New("report").Funcs(funcs).Parse(string(raw))
	if err != nil {
		return "", fmt.Errorf("parse template %s: %w", path, err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, report); err != nil {
		return "", fmt.Errorf("execute template %s: %w", path, err)
	}
	return buf.String(), nil
}
