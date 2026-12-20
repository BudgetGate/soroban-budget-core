package main

import (
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// simulationHint is one failure core can explain. Both the host's error and, where the capture has
// one, the message of an "error" diagnostic event must match, so another failure with the same
// error code gets no wrong advice. Each one matches a captured response in testdata/simulate_error_*.
type simulationHint struct {
	code, message, advice string
}

var simulationHints = []simulationHint{
	{"Error(Contract, #6)", "account entry is missing",
		"an account used by the call does not exist on this network. If it is the source account, fund it (friendbot on testnet) or build the fixture with an existing account; testnet resets also remove accounts."},
	{"Error(Storage, MissingValue)", "trying to get non-existing value for contract instance",
		"the contract was not found on this network. Check the contract ID and that --rpc-url points to the network it is deployed on; after a testnet reset, deploy it again."},
	{"Error(Value, UnexpectedType)", "",
		"a value has the wrong type, usually an argument. Compare the fixture's arguments with the function's signature (for example i128, not u32, for a token amount)."},
	{"Error(Auth, InvalidAction)", "Unauthorized function call for address",
		"the call lacks an authorization from an address that must approve it. Rebuild the fixture with that address's authorization, or without any authorization entries so the simulation records the ones it needs."},
	// The host reports a panic and an argument the contract cannot decode in exactly the same way.
	{"Error(WasmVm, InvalidAction)", "VM call trapped: UnreachableCodeReached",
		"the contract panicked. Check the state and arguments the call needs; an argument of the wrong type also ends this way."},
}

// simulationAdvice returns advice for a failed simulation with a known cause, or "".
func simulationAdvice(simError string, events []string) string {
	for _, h := range simulationHints {
		if strings.Contains(simError, h.code) && (h.message == "" || hasErrorMessage(events, h.message)) {
			return h.advice
		}
	}
	return ""
}

// hasErrorMessage reports whether an "error" diagnostic event carries exactly this message.
func hasErrorMessage(events []string, message string) bool {
	for _, raw := range events {
		var ev xdr.DiagnosticEvent
		if err := xdr.SafeUnmarshalBase64(raw, &ev); err != nil || ev.Event.Body.V0 == nil {
			continue
		}
		body := ev.Event.Body.V0
		if len(body.Topics) == 0 {
			continue
		}
		if sym, ok := body.Topics[0].GetSym(); !ok || sym != "error" {
			continue
		}
		values := []xdr.ScVal{body.Data}
		if vec, ok := body.Data.GetVec(); ok && vec != nil {
			values = *vec
		}
		for _, v := range values {
			if s, ok := v.GetStr(); ok && string(s) == message {
				return true
			}
		}
	}
	return false
}
