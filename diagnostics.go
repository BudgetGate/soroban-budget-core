package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// Limits on the diagnostic events printed for one failed call. The host records events in order and
// the failure comes last, so when there are too many, the earliest are left out.
const (
	maxDiagnosticEvents = 20
	maxDiagnosticRunes  = 300
)

// simulationError is a simulation the RPC ran and that failed, for example because a contract
// panicked. Events are the diagnostic events the response carried (base64 DiagnosticEvent XDR).
type simulationError struct {
	Message string
	Events  []string
	// Hint is advice for a common failure, or empty.
	Hint string
}

func (e *simulationError) Error() string {
	if e.Hint != "" {
		return "simulation failed: " + e.Message + "\nHint: " + e.Hint
	}
	return "simulation failed: " + e.Message
}

// writeDiagnostics prints the diagnostic events of a failed simulation in err's chain, in order,
// after the error itself has been printed. It prints nothing for any other error.
func writeDiagnostics(w io.Writer, err error) {
	var simErr *simulationError
	if !errors.As(err, &simErr) || len(simErr.Events) == 0 {
		return
	}
	fmt.Fprintln(w, "Diagnostic events of the failed simulation, in order:")
	events, first := simErr.Events, 0
	if len(events) > maxDiagnosticEvents {
		first = len(events) - maxDiagnosticEvents
		fmt.Fprintf(w, "  (%d earlier events not shown)\n", first)
	}
	undecoded := 0
	for i, raw := range events[first:] {
		line, err := formatDiagnosticEvent(raw)
		if err != nil {
			undecoded++
			continue
		}
		if r := []rune(line); len(r) > maxDiagnosticRunes {
			line = fmt.Sprintf("%s… (%d characters cut)", string(r[:maxDiagnosticRunes]), len(r)-maxDiagnosticRunes)
		}
		fmt.Fprintf(w, "  %d. %s\n", first+i+1, line)
	}
	if undecoded > 0 {
		fmt.Fprintf(w, "  (%d events could not be decoded and were skipped)\n", undecoded)
	}
}

// formatDiagnosticEvent renders one event as "[contract] topic, topic: data".
func formatDiagnosticEvent(raw string) (string, error) {
	var ev xdr.DiagnosticEvent
	if err := xdr.SafeUnmarshalBase64(raw, &ev); err != nil {
		return "", err
	}
	if ev.Event.Body.V0 == nil {
		return "", errors.New("unknown event version")
	}
	topics := make([]string, 0, len(ev.Event.Body.V0.Topics))
	for i, t := range ev.Event.Body.V0.Topics {
		// fn_call names the called contract by its raw id; show the address people know it by.
		if i == 1 && topics[0] == "fn_call" && t.Type == xdr.ScValTypeScvBytes && len(*t.Bytes) == 32 {
			if id, err := strkey.Encode(strkey.VersionByteContract, *t.Bytes); err == nil {
				topics = append(topics, id)
				continue
			}
		}
		topics = append(topics, formatScVal(t))
	}
	line := strings.Join(topics, ", ") + ": " + formatScVal(ev.Event.Body.V0.Data)
	if id := ev.Event.ContractId; id != nil {
		if s, err := strkey.Encode(strkey.VersionByteContract, id[:]); err == nil {
			line = "[" + s + "] " + line
		}
	}
	return line, nil
}
