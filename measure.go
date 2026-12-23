package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// probeTimeout bounds the request that tells a broken connection from one broken call.
const probeTimeout = 10 * time.Second

// callFailure is a fixture call that could not be measured. What is the start of its message.
type callFailure struct {
	Name string
	What string
	Err  error
}

func (f callFailure) write(w io.Writer) {
	fmt.Fprintf(w, "%s %s: %v\n", f.What, f.Name, f.Err)
	writeDiagnostics(w, f.Err)
}

// measureCall measures one fixture call.
func measureCall(ctx context.Context, rpcURL string, f FixtureEntry, caps map[string]int64, onRetry func(attempt int)) (measuredCall, *callFailure) {
	res, sim, err := measureResources(ctx, rpcURL, f.XDR, onRetry)
	if err != nil {
		return measuredCall{}, &callFailure{Name: f.Name, What: "Failed to measure resources for", Err: err}
	}

	// Memory is only available from the legacy cost field; record it as unknown otherwise.
	var memBytes *int64
	if sim.Result.Cost != nil {
		memBytes, err = parseOptionalInt(sim.Result.Cost.MemoryBytes)
		if err != nil {
			return measuredCall{}, &callFailure{Name: f.Name, What: "Invalid memBytes for", Err: err}
		}
	}

	fc := FunctionCost{
		Name:            f.Name,
		FixtureID:       f.FixtureID,
		CPUInstructions: res.CPUInstructions,
		MemoryBytes:     memBytes,
		ReadBytes:       res.ReadBytes,
		WriteBytes:      res.WriteBytes,
		ReadEntries:     &res.ReadEntries,
		WriteEntries:    &res.WriteEntries,
	}
	fc.PctOfNetworkCap = pctOfNetworkCap(fc, caps)
	txSize, txSizeKnown, err := txSizeBytes(f.XDR, sim)
	if err != nil {
		return measuredCall{}, &callFailure{Name: f.Name, What: "Cannot compute transaction size for", Err: err}
	}
	eventsSize, err := eventsAndReturnSize(sim)
	if err != nil {
		return measuredCall{}, &callFailure{Name: f.Name, What: "Cannot decode events or return value for", Err: err}
	}
	return measuredCall{Name: f.Name, Cost: fc, Sim: sim, Footprint: res.Footprint, DiskReadEntries: res.DiskReadEntries, TxSize: txSize, TxSizeKnown: txSizeKnown, EventsSize: eventsSize}, nil
}

// measureFixture measures the calls in order. Without keepGoing it stops at the first failure.
// With it, a failed call is recorded and the rest are still measured, unless the RPC itself has
// stopped answering: then every later call would fail the same way, and stopped is true.
// Each failure is printed to stderr as it happens; progress lines go to progressOut.
func measureFixture(ctx context.Context, rpcURL string, fixtures []FixtureEntry, caps map[string]int64, keepGoing bool, concurrency int, stderr, progressOut io.Writer) (calls []measuredCall, failures []callFailure, stopped bool) {
	type result struct {
		call    measuredCall
		failure *callFailure
		done    bool
	}
	total := len(fixtures)
	results := make([]result, total)
	measureStart := time.Now()
	progress := &progressWriter{w: progressOut}
	parent := ctx
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range max(1, min(concurrency, total)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if ctx.Err() != nil {
					continue
				}
				f := fixtures[idx]
				progress.printf("Measuring %d/%d: %s...\n", idx+1, total, f.Name)
				start := time.Now()
				call, failure := measureCall(ctx, rpcURL, f, caps, func(attempt int) {
					progress.printf("Ledger closed between simulations for %s; measuring again (attempt %d/%d)...\n", f.Name, attempt, measureAttempts)
				})
				results[idx] = result{call: call, failure: failure, done: true}
				if failure != nil {
					if !keepGoing {
						cancel() // the run stops at the first failure, as it does with one call at a time
					}
					continue
				}
				progress.printf("Measured %d/%d: %s in %s\n", idx+1, total, f.Name, time.Since(start).Round(time.Millisecond))
			}
		}()
	}
	for i := range fixtures {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	// Results are reported in fixture order, whatever order the calls finished in.
	for i, r := range results {
		if !r.done {
			continue // not started: an earlier failure stopped the run
		}
		if r.failure == nil {
			calls = append(calls, r.call)
			continue
		}
		if !keepGoing && parent.Err() == nil && errors.Is(r.failure.Err, context.Canceled) {
			continue // cancelled because another call failed first
		}
		r.failure.write(stderr)
		failures = append(failures, *r.failure)
		if !keepGoing {
			return calls, failures, true
		}
		var unusable *unusableRPCError
		if !errors.As(r.failure.Err, &unusable) {
			continue // the RPC answered, so the problem is this call
		}
		if i == total-1 {
			continue
		}
		if err := probeRPC(ctx, rpcURL); err != nil {
			fmt.Fprintf(stderr, "Stopping early: the RPC does not answer other requests either (%v), so the remaining calls would fail too.\n", err)
			return calls, failures, true
		}
	}
	// Ctrl-C or --max-duration ended the run: whatever was not measured is missing.
	if parent.Err() != nil {
		return calls, failures, true
	}
	noun := "calls"
	if total == 1 {
		noun = "call"
	}
	progress.printf("Measured %d %s in %s.\n", total, noun, time.Since(measureStart).Round(time.Millisecond))
	return calls, failures, false
}

// probeRPC asks the RPC for something no fixture call influences.
func probeRPC(ctx context.Context, rpcURL string) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	_, err := postJSONRPC(ctx, rpcURL, "getNetwork", nil)
	return err
}

// writeFailureSummary lists every failed call on one line each. untried is the number of calls that
// were never simulated because the run stopped early.
func writeFailureSummary(w io.Writer, failures []callFailure, total, untried int) {
	fmt.Fprintf(w, "Failing: %d of %d calls could not be measured:\n", len(failures), total)
	for _, f := range failures {
		msg := strings.Join(strings.Fields(f.Err.Error()), " ")
		fmt.Fprintf(w, "  - %s: %s\n", f.Name, truncate(printable(msg), maxDiagnosticRunes))
	}
	if untried > 0 {
		fmt.Fprintf(w, "The run stopped early: %d more were not tried.\n", untried)
	}
}

// markFailedCalls adds a row for each call that could not be measured, and drops the row that would
// report it as removed: the function still exists, only its cost is unknown.
func markFailedCalls(results []DiffResult, failures []callFailure) []DiffResult {
	failed := make(map[string]bool, len(failures))
	for _, f := range failures {
		failed[f.Name] = true
	}
	var out []DiffResult
	for _, r := range results {
		if !r.Removed || !failed[r.FunctionName] {
			out = append(out, r)
		}
	}
	for _, f := range failures {
		out = append(out, DiffResult{FunctionName: f.Name, Failed: true})
	}
	return out
}
