package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// Transaction size limit (#126) and contract events plus return value limit (#127). Neither is a
// snapshot metric, so neither changes the snapshot schema; both are shown per measured call in
// the report of a fixture run.

// txSizeBytes returns the XDR size of the transaction that would be submitted: the fixture's v1
// envelope with the simulation's SorobanTransactionData and auth entries attached, exactly the
// fields the network checks against ConfigSettingContractBandwidthV0.txMaxSizeBytes. Signatures
// added later by --execute are not included. ok is false when the fixture XDR is not a v1
// envelope core can rebuild, so the report shows n/a instead of a made-up size.
func txSizeBytes(fixtureXDR string, sim *SimulateTransactionResponse) (size int64, ok bool, err error) {
	var env xdr.TransactionEnvelope
	if err := xdr.SafeUnmarshalBase64(fixtureXDR, &env); err != nil || env.Type != xdr.EnvelopeTypeEnvelopeTypeTx || env.V1 == nil {
		return 0, false, nil
	}
	tx := env.V1.Tx
	if len(tx.Operations) != 1 || tx.Operations[0].Body.InvokeHostFunctionOp == nil {
		return 0, false, nil
	}

	var txData xdr.SorobanTransactionData
	if err := xdr.SafeUnmarshalBase64(sim.Result.TransactionData, &txData); err != nil {
		return 0, false, fmt.Errorf("failed to decode transactionData XDR: %w", err)
	}

	op := tx.Operations[0]
	invoke := *op.Body.InvokeHostFunctionOp
	invoke.Auth = nil
	if len(sim.Result.Results) > 0 {
		for _, raw := range sim.Result.Results[0].Auth {
			var entry xdr.SorobanAuthorizationEntry
			if err := xdr.SafeUnmarshalBase64(raw, &entry); err != nil {
				return 0, false, fmt.Errorf("failed to decode an auth entry: %w", err)
			}
			invoke.Auth = append(invoke.Auth, entry)
		}
	}
	op.Body.InvokeHostFunctionOp = &invoke
	tx.Operations = []xdr.Operation{op}
	tx.Ext = xdr.TransactionExt{V: 1, SorobanData: &txData}

	var buf bytes.Buffer
	if _, err := xdr.Marshal(&buf, xdr.TransactionEnvelope{Type: xdr.EnvelopeTypeEnvelopeTypeTx, V1: &xdr.TransactionV1Envelope{Tx: tx}}); err != nil {
		return 0, false, fmt.Errorf("failed to encode the transaction envelope: %w", err)
	}
	return int64(buf.Len()), true, nil
}

// eventsAndReturnSize returns the combined XDR size of what counts toward
// ConfigSettingContractEventsV0.txMaxContractEventsSizeBytes: every successful contract event
// (diagnostic events and events from failed calls do not count) plus the top-level return value.
// A response without events or results gives zero; a value that cannot be decoded is an error.
func eventsAndReturnSize(sim *SimulateTransactionResponse) (int64, error) {
	var total int64
	for _, raw := range sim.Result.Events {
		var ev xdr.DiagnosticEvent
		if err := xdr.SafeUnmarshalBase64(raw, &ev); err != nil {
			return 0, fmt.Errorf("failed to decode an event XDR: %w", err)
		}
		if ev.Event.Type == xdr.ContractEventTypeDiagnostic || !ev.InSuccessfulContractCall {
			continue
		}
		var buf bytes.Buffer
		if _, err := xdr.Marshal(&buf, ev.Event); err != nil {
			return 0, fmt.Errorf("failed to encode a contract event: %w", err)
		}
		total += int64(buf.Len())
	}
	if len(sim.Result.Results) > 0 && sim.Result.Results[0].XDR != "" {
		raw, err := base64.StdEncoding.DecodeString(sim.Result.Results[0].XDR)
		if err != nil {
			return 0, fmt.Errorf("failed to decode the return value: %w", err)
		}
		var v xdr.ScVal
		if err := xdr.SafeUnmarshal(raw, &v); err != nil {
			return 0, fmt.Errorf("failed to decode the return value XDR: %w", err)
		}
		total += int64(len(raw))
	}
	return total, nil
}

// FormatCallSizes renders the two informational sections: transaction size and events plus return
// value size, each against its live network limit. It also returns the names of calls whose size
// is above the cap warning level, for --fail-on-cap-warning.
func FormatCallSizes(calls []measuredCall, caps NetworkCaps, capWarningPct float64) (string, []string) {
	txLimit, eventsLimit := caps.Limits[metricTxSize], caps.Limits[metricEventsSize]
	var b strings.Builder
	var warnings []string

	section := func(title, note string, limit int64, values func(measuredCall) (int64, bool)) {
		fmt.Fprintf(&b, "\n### %s (simulated)\n\n%s\n\n", title, note)
		fmt.Fprintf(&b, "| Function | Bytes | %% of Limit | Status |\n|----------|-------|------------|--------|\n")
		for _, c := range calls {
			value, known := values(c)
			name := escapeCell(c.Name)
			if !known {
				fmt.Fprintf(&b, "| %s | n/a | n/a | %s |\n", name, statusDash.render(false))
				continue
			}
			if limit <= 0 {
				fmt.Fprintf(&b, "| %s | %d | n/a | %s |\n", name, value, statusOK.render(false))
				continue
			}
			pct := float64(value) / float64(limit) * 100
			status := statusOK.render(false)
			if capWarningPct > 0 && pct > capWarningPct {
				status = statusCapWarning.render(false)
				warnings = append(warnings, fmt.Sprintf("%s: %s (%.2f%% of %d bytes)", c.Name, title, pct, limit))
			}
			fmt.Fprintf(&b, "| %s | %d | %.2f%% | %s |\n", name, value, pct, status)
		}
	}

	section("Transaction size", fmt.Sprintf("Size of the transaction envelope with the simulation's resource data and auth attached, against the network's tx_max_size_bytes limit (%s bytes at protocol %d, ledger %d). Signatures added at submission are not included.", formatCount(txLimit), caps.ProtocolVersion, caps.Ledger), txLimit,
		func(c measuredCall) (int64, bool) { return c.TxSize, c.TxSizeKnown })
	section("Events and return value size", fmt.Sprintf("XDR size of successful contract events plus the top-level return value, against the network's tx_max_contract_events_size_bytes limit (%s bytes at protocol %d, ledger %d). Diagnostic events and events from failed calls do not count.", formatCount(eventsLimit), caps.ProtocolVersion, caps.Ledger), eventsLimit,
		func(c measuredCall) (int64, bool) { return c.EventsSize, true })
	return b.String(), warnings
}
