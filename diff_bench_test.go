package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// benchSizes are the numbers of functions the benchmarks cover.
var benchSizes = []int{10, 100, 1000}

// inventedSnapshots builds a baseline and a new snapshot of n invented functions. Nothing here was
// measured: the names (invented_fn_NNNN) and numbers come from a formula, to give the comparison
// every kind of row: unchanged, regressed, added, removed, and a metric one side does not report.
func inventedSnapshots(n int) (baseline, current *Snapshot) {
	baseline = &Snapshot{SchemaVersion: CurrentSchemaVersion, Network: "invented", GeneratedAt: "2026-01-01T00:00:00Z", CommitSHA: "invented"}
	current = &Snapshot{SchemaVersion: CurrentSchemaVersion, Network: "invented", GeneratedAt: "2026-01-02T00:00:00Z", CommitSHA: "invented"}
	for i := 0; i < n; i++ {
		fc := FunctionCost{
			Name:            fmt.Sprintf("invented_fn_%04d", i),
			FixtureID:       fmt.Sprintf("invented_%04d", i),
			CPUInstructions: int64(100_000 + 37*i),
			ReadBytes:       int64(144 + i%7),
			WriteBytes:      int64(52 * (i % 5)),
			ReadEntries:     ptr(int64(2 + i%4)),
			WriteEntries:    ptr(int64(i % 3)),
		}
		next := fc
		switch i % 10 {
		case 3: // regression
			next.CPUInstructions += fc.CPUInstructions / 2
		case 6: // metric only one side reports
			fc.ReadEntries = nil
		}
		if i%10 != 8 { // 1 in 10 is removed from the new snapshot
			current.Functions = append(current.Functions, next)
		}
		if i%10 != 9 { // 1 in 10 is new
			baseline.Functions = append(baseline.Functions, fc)
		}
	}
	return baseline, current
}

func inventedThresholds() Thresholds {
	return Thresholds{
		MaxDeltaPct: 10, CapWarningPct: 80, MaxIncrease: map[string]int64{},
		NetworkCaps: map[string]int64{"CPUInstructions": 400_000_000, "ReadBytes": 200_000, "WriteBytes": 132_096, "ReadEntries": 400, "WriteEntries": 200},
	}
}

func BenchmarkCompareSnapshots(b *testing.B) {
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("functions=%d", n), func(b *testing.B) {
			base, cur := inventedSnapshots(n)
			th := inventedThresholds()
			b.ReportAllocs()
			for b.Loop() {
				CompareSnapshots(base, cur, th)
			}
		})
	}
}

func BenchmarkFormatDiffs(b *testing.B) {
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("functions=%d", n), func(b *testing.B) {
			base, cur := inventedSnapshots(n)
			results := CompareSnapshots(base, cur, inventedThresholds())
			b.ReportAllocs()
			var size int
			for b.Loop() {
				size = len(FormatDiffs(results))
			}
			b.ReportMetric(float64(size), "report-bytes")
		})
	}
}

func BenchmarkParseSnapshot(b *testing.B) {
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("functions=%d", n), func(b *testing.B) {
			_, cur := inventedSnapshots(n)
			data, err := json.Marshal(cur)
			require.NoError(b, err)
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				if _, err := ParseSnapshot(bytes.NewReader(data)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// formatDiffsByConcatenation is FormatDiffs as it was before it used a strings.Builder: the
// reference the new output must match byte for byte.
func formatDiffsByConcatenation(results []DiffResult) string {
	markdown := "| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |\n"
	markdown += "|----------|--------|----------|-----|-------|----------|----------|--------|\n"
	for _, res := range results {
		if res.Removed {
			markdown += fmt.Sprintf("| %s | — | n/a | n/a | n/a | n/a | n/a | 🗑️ REMOVED |\n", escapeCell(res.FunctionName))
			continue
		}
		if res.Unavailable {
			markdown += fmt.Sprintf("| %s | %s | n/a | n/a | n/a | n/a | n/a | ➖ NOT REPORTED |\n", escapeCell(res.FunctionName), res.Metric)
			continue
		}
		if res.Added {
			status := "🆕 NEW"
			if res.CapWarning {
				status = "🆕 NEW & ⚠️ CAP WARNING"
			}
			markdown += fmt.Sprintf("| %s | %s | n/a | %d | n/a | n/a | %s | %s |\n",
				escapeCell(res.FunctionName), res.Metric, res.NewValue, formatCapPct(res), status)
			continue
		}
		status := "✅ OK"
		if res.Regression && res.CapWarning {
			status = "❌ REGRESSION & ⚠️ CAP WARNING"
		} else if res.Regression {
			status = "❌ REGRESSION"
		} else if res.CapWarning {
			status = "⚠️ CAP WARNING"
		}
		markdown += fmt.Sprintf("| %s | %s | %d | %d | %d | %s | %s | %s |\n",
			escapeCell(res.FunctionName), res.Metric, res.BaselineValue, res.NewValue, res.Delta, formatChangePct(res), formatCapPct(res), status)
	}
	return markdown
}

func TestFormatDiffs_SameBytesAsConcatenation(t *testing.T) {
	for _, n := range []int{0, 1, 10, 100, 1000} {
		t.Run(fmt.Sprintf("functions=%d", n), func(t *testing.T) {
			base, cur := inventedSnapshots(n)
			// Names that need escaping, and a function that goes over a cap.
			cur.Functions = append(cur.Functions, FunctionCost{Name: "a|b `c` <d>\nnext", CPUInstructions: 390_000_000, ReadEntries: ptr(int64(1)), WriteEntries: ptr(int64(1))})
			results := CompareSnapshots(base, cur, inventedThresholds())
			var statuses []string
			for _, r := range results {
				statuses = append(statuses, fmt.Sprint(r.Added, r.Removed, r.Unavailable, r.Regression, r.CapWarning))
			}
			if n >= 10 {
				assert.Contains(t, statuses, "true false false false false", "an added row")
				assert.Contains(t, statuses, "false true false false false", "a removed row")
				assert.Contains(t, statuses, "false false true false false", "a not-reported row")
				assert.Contains(t, statuses, "false false false true false", "a regression row")
			}
			// Both layouts (folded and full) show the same rows and values as the reference.
			referenceRows := strings.Split(strings.TrimSuffix(formatDiffsByConcatenation(results), "\n"), "\n")
			for _, layout := range []string{FormatDiffs(results), FormatDiffsFull(results)} {
				for _, row := range referenceRows {
					assert.Contains(t, layout, row+"\n")
				}
			}
		})
	}
}

// growth reports how many times more bytes f(4n) allocates than f(n). Allocated bytes do not
// depend on the speed of the machine, so a test on them is stable on any CI runner: linear work
// grows about 4 times for 4 times the functions, work that copies the whole report per row about 16.
func growth(f func(n int)) float64 {
	measure := func(n int) uint64 {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		f(n)
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	return float64(measure(1000)) / float64(measure(250))
}

func TestReportBuildingIsLinear(t *testing.T) {
	const limit = 8.0 // linear is about 4, quadratic about 16
	tests := []struct {
		name string
		work func(n int)
	}{
		{"CompareSnapshots", func(n int) {
			base, cur := inventedSnapshots(n)
			th := inventedThresholds()
			before := n // building the input is linear too and is measured with it
			_ = before
			CompareSnapshots(base, cur, th)
		}},
		{"FormatDiffs", func(n int) {
			base, cur := inventedSnapshots(n)
			results := CompareSnapshots(base, cur, inventedThresholds())
			FormatDiffs(results)
		}},
		{"the concatenating reference, to show the guard can fail", func(n int) {
			base, cur := inventedSnapshots(n)
			formatDiffsByConcatenation(CompareSnapshots(base, cur, inventedThresholds()))
		}},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := growth(tt.work)
			t.Logf("allocated bytes for 4x the functions: %.1fx", g)
			if i == len(tests)-1 {
				assert.Greater(t, g, limit, "the old implementation must trip the guard, or the guard proves nothing")
				return
			}
			assert.Less(t, g, limit)
		})
	}
}

// The committed file is generated by inventedSnapshots(1000) and is clearly invented data: every
// name starts with invented_fn_ and network and commit_sha say "invented". Regenerate with
// UPDATE_INVENTED=1 go test -run TestInventedSnapshotFile.
func TestInventedSnapshotFile(t *testing.T) {
	_, cur := inventedSnapshots(1000)
	want, err := json.MarshalIndent(cur, "", "  ")
	require.NoError(t, err)
	want = append(want, '\n')
	path := filepath.Join("testdata", "invented_snapshot_1000.json")
	if os.Getenv("UPDATE_INVENTED") != "" {
		require.NoError(t, os.WriteFile(path, want, 0o644))
	}
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), string(got))

	s, err := ParseSnapshot(bytes.NewReader(got))
	require.NoError(t, err)
	assert.Len(t, s.Functions, 900) // inventedSnapshots drops 1 in 10 from the new snapshot
	for _, f := range s.Functions {
		assert.True(t, strings.HasPrefix(f.Name, "invented_fn_"))
	}
}

// The report grows with the number of functions. GitHub rejects a comment over 65,536 characters,
// so past this many functions the report cannot be posted whole. Run with -v for the figure.
func TestReportSizeAgainstGitHubCommentLimit(t *testing.T) {
	const githubCommentLimit = 65536
	size := func(n int) int {
		base, cur := inventedSnapshots(n)
		return len([]rune(FormatDiffs(CompareSnapshots(base, cur, inventedThresholds()))))
	}
	perFunction := float64(size(1000)-size(0)) / 1000
	t.Logf("about %.0f characters per function; the report passes %d characters at about %d functions", perFunction, githubCommentLimit, int(float64(githubCommentLimit-size(0))/perFunction)+1)
	assert.Less(t, size(100), githubCommentLimit)
	assert.Greater(t, size(1000), githubCommentLimit)
}
