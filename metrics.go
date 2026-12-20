package main

import (
	"fmt"
	"math"
	"strconv"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// Names of the core_metrics events core reads, as in testdata/gettransaction_success.json.
const (
	metricCPU    = "cpu_insn"
	metricMemory = "mem_byte"
)

// coreMetric returns the value of a core_metrics diagnostic event, or nil when the network did not
// report it. Only events without a contract ID count: a contract could emit the same topics.
func coreMetric(events []string, name string) *int64 {
	for _, raw := range events {
		var ev xdr.DiagnosticEvent
		if err := xdr.SafeUnmarshalBase64(raw, &ev); err != nil || ev.Event.ContractId != nil || ev.Event.Body.V0 == nil {
			continue
		}
		topics := ev.Event.Body.V0.Topics
		if len(topics) != 2 {
			continue
		}
		kind, ok1 := topics[0].GetSym()
		metric, ok2 := topics[1].GetSym()
		if !ok1 || !ok2 || kind != "core_metrics" || string(metric) != name {
			continue
		}
		if v, ok := ev.Event.Body.V0.Data.GetU64(); ok && v <= math.MaxInt64 {
			n := int64(v)
			return &n
		}
	}
	return nil
}

// metricText renders a metric of a submitted call.
func metricText(v *int64) string {
	if v == nil {
		return "not reported"
	}
	return strconv.FormatInt(*v, 10)
}

// executedCells returns the executed CPU, its difference from the simulation, and the memory. A
// call that failed stopped early, so its CPU is not compared.
func executedCells(r ExecResult) (cpu, diff, memory string) {
	if !r.Ran && !r.Failed() {
		return "–", "–", "–"
	}
	cpu, diff, memory = metricText(r.ExecutedCPU), "–", metricText(r.ExecutedMemory)
	if r.Ran && r.ExecutedCPU != nil && r.SimulatedCPU > 0 {
		d := *r.ExecutedCPU - r.SimulatedCPU
		diff = fmt.Sprintf("%+d (%+.2f%%)", d, float64(d)/float64(r.SimulatedCPU)*100)
	}
	return cpu, diff, memory
}
