package recordedrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

// Recorder is a proxy that forwards each JSON-RPC request to a real RPC and writes down the answer.
// Point the program at Recorder.URL, run it, then take the result with Recording.
type Recorder struct {
	// URL is the address to give the program as its RPC URL.
	URL string

	upstream string
	client   *http.Client
	ignore   map[string][]string
	srv      *httptest.Server
	mu       sync.Mutex
	calls    []Call
	network  string
	protocol int
}

// NewRecorder starts a recording proxy for upstream. ignore maps a method to the top-level params
// keys that must be left out when a later request is matched (see Call.IgnoreParams).
func NewRecorder(upstream string, client *http.Client, ignore map[string][]string) *Recorder {
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	r := &Recorder{upstream: upstream, client: client, ignore: ignore}
	r.srv = httptest.NewServer(http.HandlerFunc(r.handle))
	r.URL = r.srv.URL
	return r
}

// Close stops the proxy.
func (r *Recorder) Close() { r.srv.Close() }

func (r *Recorder) handle(w http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var rpc struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &rpc); err != nil {
		http.Error(w, "not JSON-RPC: "+err.Error(), http.StatusBadRequest)
		return
	}
	out, err := http.NewRequestWithContext(req.Context(), http.MethodPost, r.upstream, bytes.NewReader(body))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	for k, v := range req.Header {
		// Accept-Encoding is left to the transport so the answer arrives decompressed and can be recorded.
		if strings.EqualFold(k, "Accept-Encoding") {
			continue
		}
		out.Header[k] = v
	}
	resp, err := r.client.Do(out)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if resp.StatusCode == http.StatusOK && json.Valid(answer) {
		r.record(rpc.Method, rpc.Params, answer)
	}
	for k, v := range resp.Header {
		if strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "Content-Encoding") {
			continue
		}
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(answer)
}

func (r *Recorder) record(method string, params, answer json.RawMessage) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := Call{Method: method, Response: json.RawMessage(bytes.TrimSpace(answer)), IgnoreParams: r.ignore[method]}
	if len(bytes.TrimSpace(params)) > 0 {
		c.Params = params
	}
	r.calls = append(r.calls, c)
	if method == "getNetwork" {
		r.noteNetwork(answer)
	}
}

// noteNetwork reads the passphrase and protocol version out of a getNetwork response. The caller
// holds r.mu.
func (r *Recorder) noteNetwork(answer []byte) {
	var n struct {
		Result struct {
			Passphrase      string `json:"passphrase"`
			ProtocolVersion int    `json:"protocolVersion"`
		} `json:"result"`
	}
	if json.Unmarshal(answer, &n) == nil && n.Result.Passphrase != "" {
		r.network, r.protocol = n.Result.Passphrase, n.Result.ProtocolVersion
	}
}

// ProbeNetwork asks the upstream RPC which network and protocol it serves, unless the run already
// asked. The probe is not added to the recorded calls: it only fills in the header of the recording.
func (r *Recorder) ProbeNetwork(ctx context.Context) error {
	r.mu.Lock()
	known := r.network != ""
	r.mu.Unlock()
	if known {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.upstream, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"getNetwork"}`))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		return fmt.Errorf("getNetwork probe: %w", err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("getNetwork probe: %w", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.noteNetwork(answer)
	if r.network == "" {
		return fmt.Errorf("getNetwork probe: the answer has no passphrase")
	}
	return nil
}

// Recording returns what was recorded so far. The date, name and notes are the caller's. It fails
// when the network is unknown (no getNetwork call was seen and ProbeNetwork was not called), because
// the recording must say which network and protocol it comes from.
func (r *Recorder) Recording(name, notes string, at time.Time) (*Recording, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.network == "" {
		return nil, fmt.Errorf("the network and protocol are unknown (no getNetwork call was recorded); nothing recorded")
	}
	rec := &Recording{
		Name:       name,
		RecordedAt: at.UTC().Format("2006-01-02"),
		Network:    r.network,
		Protocol:   r.protocol,
		Source:     r.upstream,
		Notes:      notes,
		Calls:      append([]Call(nil), r.calls...),
	}
	return rec, rec.Validate()
}
