// Package recordedrpc serves recorded Soroban RPC responses to tests and records new ones.
//
// It is for tests only. Nothing in the released binary imports it, and TestBinaryDoesNotLinkRecordedRPC
// in the repository root fails if that ever changes: core must never be able to answer a measurement
// from recorded data. The recordings themselves live in testdata/recorded/.
package recordedrpc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

// Recording is one captured run: every RPC call the program made, with the answer it got.
type Recording struct {
	// Name says what the run was, for example "no-change".
	Name string `json:"name"`
	// RecordedAt is the UTC date of the capture, YYYY-MM-DD.
	RecordedAt string `json:"recorded_at"`
	// Network is the passphrase the RPC reported through getNetwork.
	Network string `json:"network"`
	// Protocol is the protocol version the RPC reported through getNetwork.
	Protocol int `json:"protocol"`
	// Source is the RPC the answers came from.
	Source string `json:"source"`
	// Notes says how the run was made (the command, what the fixture was).
	Notes string `json:"notes,omitempty"`
	// Calls are in the order they were made.
	Calls []Call `json:"calls"`
}

// Call is one request and the response it got.
type Call struct {
	Method string `json:"method"`
	// Params is the "params" member of the request, as sent.
	Params json.RawMessage `json:"params,omitempty"`
	// IgnoreParams lists top-level keys of Params left out when a request is matched with this call.
	// Use it for a value that cannot be the same in a later run, such as the signed envelope of
	// sendTransaction (it carries a key and signature the replaying test does not have).
	IgnoreParams []string `json:"ignore_params,omitempty"`
	// Response is the complete JSON-RPC response body, exactly as the RPC sent it.
	Response json.RawMessage `json:"response"`
}

// Load reads and checks a recording file.
func Load(path string) (*Recording, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rec Recording
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rec); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := rec.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &rec, nil
}

// Validate checks that a recording says where and when it was made and that every call is usable.
func (r *Recording) Validate() error {
	switch {
	case r.Name == "":
		return fmt.Errorf("recording has no name")
	case r.RecordedAt == "":
		return fmt.Errorf("recording %q has no recorded_at date", r.Name)
	case r.Network == "":
		return fmt.Errorf("recording %q has no network", r.Name)
	case r.Protocol <= 0:
		return fmt.Errorf("recording %q has no protocol version", r.Name)
	case r.Source == "":
		return fmt.Errorf("recording %q has no source", r.Name)
	case len(r.Calls) == 0:
		return fmt.Errorf("recording %q has no calls", r.Name)
	}
	for i, c := range r.Calls {
		if c.Method == "" {
			return fmt.Errorf("recording %q call %d has no method", r.Name, i)
		}
		if !json.Valid(c.Response) {
			return fmt.Errorf("recording %q call %d (%s) has no valid response", r.Name, i, c.Method)
		}
	}
	return nil
}

// Save writes the recording as indented JSON.
func (r *Recording) Save(path string) error {
	if err := r.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// Key is what a request is matched on: the method and the canonical form of its params without the
// ignored keys. Two requests with the same key get the same recorded answer.
func Key(method string, params json.RawMessage, ignore []string) (string, error) {
	canon, err := canonicalParams(params, ignore)
	if err != nil {
		return "", err
	}
	return method + " " + canon, nil
}

func canonicalParams(params json.RawMessage, ignore []string) (string, error) {
	if len(bytes.TrimSpace(params)) == 0 {
		return "null", nil
	}
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", fmt.Errorf("params are not JSON: %w", err)
	}
	if m, ok := v.(map[string]any); ok {
		for _, k := range ignore {
			delete(m, k)
		}
	}
	out, err := json.Marshal(v) // map keys are written sorted
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// describe shortens a key for an error message.
func describe(key string) string {
	const max = 300
	if len(key) > max {
		return key[:max] + "..."
	}
	return key
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func methodOf(key string) string { return strings.SplitN(key, " ", 2)[0] }
