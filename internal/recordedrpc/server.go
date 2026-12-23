package recordedrpc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
)

// TB is the part of testing.TB the server needs. It is an interface so this package does not import
// "testing".
type TB interface {
	Helper()
	Errorf(format string, args ...any)
	Cleanup(func())
}

// Server answers JSON-RPC requests from a Recording and nothing else. A request that was not
// recorded fails the test and gets an HTTP 500, so a run cannot quietly measure something that was
// never captured.
//
// Requests with the same key (method and params) are answered in the order they were recorded; the
// last answer repeats, which covers polling (getTransaction answers NOT_FOUND, then SUCCESS).
type Server struct {
	// URL is the address to give the program under test as its RPC URL.
	URL string

	t    TB
	srv  *httptest.Server
	mu   sync.Mutex
	rec  *Recording
	byK  map[string][]json.RawMessage
	ign  map[string][]string // method -> ignored keys, from the recorded calls
	used map[string]int
	seen []string
}

// NewServer starts a server for rec and closes it when the test ends.
func NewServer(t TB, rec *Recording) *Server {
	t.Helper()
	if err := rec.Validate(); err != nil {
		t.Errorf("recordedrpc: %v", err)
	}
	s := &Server{t: t, rec: rec, byK: map[string][]json.RawMessage{}, ign: map[string][]string{}, used: map[string]int{}}
	for _, c := range rec.Calls {
		key, err := Key(c.Method, c.Params, c.IgnoreParams)
		if err != nil {
			t.Errorf("recordedrpc: recording %q: %v", rec.Name, err)
			continue
		}
		s.byK[key] = append(s.byK[key], c.Response)
		// A request is matched with the ignore list of its method, so every call of a method must
		// carry the same one; otherwise some recorded calls could never match.
		if prev, seen := s.ign[c.Method]; seen && !slices.Equal(prev, c.IgnoreParams) {
			t.Errorf("recordedrpc: recording %q: calls of %s have different ignore_params (%v and %v)", rec.Name, c.Method, prev, c.IgnoreParams)
		}
		s.ign[c.Method] = c.IgnoreParams
	}
	s.srv = httptest.NewServer(http.HandlerFunc(s.handle))
	s.URL = s.srv.URL
	t.Cleanup(s.srv.Close)
	return s
}

// LoadServer loads the recording at path and serves it.
func LoadServer(t TB, path string) *Server {
	t.Helper()
	rec, err := Load(path)
	if err != nil {
		t.Errorf("recordedrpc: %v", err)
		rec = &Recording{Name: path}
	}
	return NewServer(t, rec)
}

// Close stops the server. Closing is also registered with the test's cleanup, so calling it is optional.
func (s *Server) Close() { s.srv.Close() }

// Requests returns the key of every request received, in order.
func (s *Server) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen...)
}

// Unused returns the recorded calls that were never requested (method and params, shortened), so a
// test can check that the whole run was exercised.
func (s *Server) Unused() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, key := range sortedKeys(s.byK) {
		if s.used[key] == 0 {
			out = append(out, describe(key))
		}
	}
	return out
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		s.t.Errorf("recordedrpc: read request: %v", err)
		http.Error(w, "unreadable request", http.StatusBadRequest)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		s.t.Errorf("recordedrpc: request is not JSON-RPC: %v", err)
		http.Error(w, "not JSON-RPC", http.StatusBadRequest)
		return
	}
	key, err := Key(req.Method, req.Params, s.ign[req.Method])
	if err != nil {
		s.t.Errorf("recordedrpc: %v", err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	s.seen = append(s.seen, describe(key))
	answers, ok := s.byK[key]
	var resp json.RawMessage
	if ok {
		i := min(s.used[key], len(answers)-1)
		s.used[key]++
		resp = answers[i]
	}
	s.mu.Unlock()

	if !ok {
		s.t.Errorf("recordedrpc: request not recorded in %q: %s (recorded methods: %v)", s.rec.Name, describe(key), recordedMethods(s.rec))
		http.Error(w, "request not recorded", http.StatusInternalServerError)
		return
	}
	out, err := withID(resp, req.ID)
	if err != nil {
		s.t.Errorf("recordedrpc: recorded response for %s: %v", describe(key), err)
		http.Error(w, "bad recording", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out)
}

// withID gives the recorded response the id of the request it now answers.
func withID(resp, id json.RawMessage) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(resp, &m); err != nil {
		return nil, fmt.Errorf("response is not a JSON object: %w", err)
	}
	if len(id) > 0 {
		m["id"] = id
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func recordedMethods(rec *Recording) []string {
	seen := map[string]bool{}
	for _, c := range rec.Calls {
		seen[c.Method] = true
	}
	return sortedKeys(seen)
}
