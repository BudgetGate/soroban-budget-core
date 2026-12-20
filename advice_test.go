package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSimulationAdvice(t *testing.T) {
	tests := []struct {
		file, original, advice string
	}{
		{"simulate_error_missing_account.json", "Error(Contract, #6)", "does not exist on this network"},
		{"simulate_error_missing_contract.json", "Error(Storage, MissingValue)", "the contract was not found on this network"},
		{"simulate_error_wrong_type.json", "Error(Value, UnexpectedType)", "a value has the wrong type"},
		{"simulate_error_wrong_type_wasm.json", "Error(WasmVm, InvalidAction)", "an argument of the wrong type also ends this way"},
		{"simulate_error_missing_auth.json", "Error(Auth, InvalidAction)", "lacks an authorization"},
		{"simulate_error_panic.json", "Error(WasmVm, InvalidAction)", "the contract panicked"},
		{"simulate_error_missing_function.json", "Error(WasmVm, MissingValue)", ""},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			body := capturedFile(t, tt.file)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(body) }))
			defer ts.Close()
			_, err := SimulateTransaction(context.Background(), ts.URL, "AAAA")
			require.Error(t, err)
			first, hint, found := strings.Cut(err.Error(), "\n")
			assert.Equal(t, "simulation failed: HostError: "+tt.original, first, "the original text is kept")
			if tt.advice == "" {
				assert.False(t, found, "no guess for an unknown failure")
				return
			}
			assert.True(t, strings.HasPrefix(hint, "Hint: "))
			assert.Contains(t, hint, tt.advice)
			assert.NotContains(t, hint, "\n", "one extra line")
		})
	}
}

// The same error code with another cause, or without a readable event, gets no advice.
func TestSimulationAdvice_NoGuess(t *testing.T) {
	for _, e := range []string{"HostError: Error(Storage, MissingValue)", "HostError: Error(Contract, #6)", "HostError: Error(Auth, InvalidAction)"} {
		assert.Empty(t, simulationAdvice(e, nil), e)
		assert.Empty(t, simulationAdvice(e, []string{"!!"}), e)
	}
}
