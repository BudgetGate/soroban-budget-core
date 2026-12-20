package main

import (
	"encoding/json"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCoreMetric(t *testing.T) {
	var got struct {
		Result txStatus `json:"result"`
	}
	require.NoError(t, json.Unmarshal(capturedFile(t, "gettransaction_success.json"), &got))
	events := got.Result.DiagnosticEventsXDR
	cpu, mem := coreMetric(events, metricCPU), coreMetric(events, metricMemory)
	require.NotNil(t, cpu)
	require.NotNil(t, mem)
	assert.Equal(t, int64(203183), *cpu)
	assert.Equal(t, int64(51585), *mem)

	assert.Nil(t, coreMetric(events, "no_such_metric"))
	assert.Nil(t, coreMetric(nil, metricCPU))
	assert.Nil(t, coreMetric([]string{"!!"}, metricCPU))

	// A contract that emits the same topics cannot replace the network's figure.
	for _, raw := range events {
		var ev xdr.DiagnosticEvent
		require.NoError(t, xdr.SafeUnmarshalBase64(raw, &ev))
		ev.Event.ContractId = &xdr.ContractId{1}
		forged, err := xdr.MarshalBase64(ev)
		require.NoError(t, err)
		assert.Nil(t, coreMetric([]string{forged}, metricCPU))
	}
}

func TestExecutedCells(t *testing.T) {
	cpu, mem := int64(990), int64(5000)
	tests := []struct {
		name string
		res  ExecResult
		want [3]string
	}{
		{"all reported", ExecResult{Ran: true, ExecutedCPU: &cpu, ExecutedMemory: &mem, SimulatedCPU: 1000}, [3]string{"990", "-10 (-1.00%)", "5000"}},
		{"above the simulation", ExecResult{Ran: true, ExecutedCPU: &cpu, SimulatedCPU: 900}, [3]string{"990", "+90 (+10.00%)", "not reported"}},
		{"nothing reported", ExecResult{Ran: true, SimulatedCPU: 1000}, [3]string{"not reported", "–", "not reported"}},
		{"failed calls are not compared", ExecResult{Failure: "x", ExecutedCPU: &cpu, SimulatedCPU: 1000}, [3]string{"990", "–", "not reported"}},
		{"not run", ExecResult{NotRun: "x", SimulatedCPU: 1000}, [3]string{"–", "–", "–"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, d, m := executedCells(tt.res)
			assert.Equal(t, tt.want, [3]string{c, d, m})
		})
	}
}
