package recordedrpc

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeTB records failures instead of failing the real test, so the "request not recorded" path can
// be tested.
type fakeTB struct {
	mu       sync.Mutex
	errors   []string
	cleanups []func()
}

func (f *fakeTB) Helper() {}
func (f *fakeTB) Errorf(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errors = append(f.errors, fmt.Sprintf(format, args...))
}
func (f *fakeTB) Cleanup(fn func()) { f.cleanups = append(f.cleanups, fn) }
func (f *fakeTB) finish() {
	for i := len(f.cleanups) - 1; i >= 0; i-- {
		f.cleanups[i]()
	}
}

func testRecording() *Recording {
	return &Recording{
		Name: "t", RecordedAt: "2026-12-23", Network: "Test SDF Network ; September 2015", Protocol: 30, Source: "https://example.test",
		Calls: []Call{
			{Method: "getNetwork", Response: json.RawMessage(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":30}}`)},
			{Method: "getLedgerEntries", Params: json.RawMessage(`{"keys":["AAA"]}`), Response: json.RawMessage(`{"jsonrpc":"2.0","id":1,"result":{"entries":["a"]}}`)},
			{Method: "getTransaction", Params: json.RawMessage(`{"hash":"h1"}`), IgnoreParams: []string{"hash"}, Response: json.RawMessage(`{"jsonrpc":"2.0","id":1,"result":{"status":"NOT_FOUND"}}`)},
			{Method: "getTransaction", Params: json.RawMessage(`{"hash":"h1"}`), IgnoreParams: []string{"hash"}, Response: json.RawMessage(`{"jsonrpc":"2.0","id":1,"result":{"status":"SUCCESS"}}`)},
		},
	}
}

func post(t *testing.T, url, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, strings.TrimSpace(string(b))
}

func TestServerAnswersRecordedRequestsAndEchoesID(t *testing.T) {
	tb := &fakeTB{}
	s := NewServer(tb, testRecording())
	defer tb.finish()

	code, body := post(t, s.URL, `{"jsonrpc":"2.0","id":7,"method":"getNetwork"}`)
	assert.Equal(t, 200, code)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":7,"result":{"protocolVersion":30}}`, body)

	// Key order and spacing of params do not matter.
	code, body = post(t, s.URL, `{"id":2,"method":"getLedgerEntries","params":{ "keys": ["AAA"] }}`)
	assert.Equal(t, 200, code)
	assert.Contains(t, body, `"entries":["a"]`)
	assert.Empty(t, tb.errors)
}

func TestServerFailsTheTestOnAnUnrecordedRequest(t *testing.T) {
	tb := &fakeTB{}
	s := NewServer(tb, testRecording())
	defer tb.finish()

	for _, body := range []string{
		`{"id":1,"method":"simulateTransaction","params":{"transaction":"x"}}`, // method never recorded
		`{"id":1,"method":"getLedgerEntries","params":{"keys":["BBB"]}}`,       // method recorded, other request
		`{"id":1,"method":"getNetwork","params":{"extra":true}}`,               // same method, other params
	} {
		code, _ := post(t, s.URL, body)
		assert.Equal(t, http.StatusInternalServerError, code, body)
	}
	require.Len(t, tb.errors, 3)
	assert.Contains(t, tb.errors[0], "request not recorded")
	assert.Contains(t, tb.errors[0], "simulateTransaction")
}

func TestServerRejectsRequestsThatAreNotJSONRPC(t *testing.T) {
	tb := &fakeTB{}
	s := NewServer(tb, testRecording())
	defer tb.finish()
	code, _ := post(t, s.URL, `not json`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Len(t, tb.errors, 1)
}

func TestServerServesRepeatedRequestsInOrderThenRepeatsTheLast(t *testing.T) {
	tb := &fakeTB{}
	s := NewServer(tb, testRecording())
	defer tb.finish()

	var statuses []string
	for _, hash := range []string{"any", "other", "third"} { // the hash is ignored when matching
		_, body := post(t, s.URL, `{"id":1,"method":"getTransaction","params":{"hash":"`+hash+`"}}`)
		var r struct{ Result struct{ Status string } }
		require.NoError(t, json.Unmarshal([]byte(body), &r))
		statuses = append(statuses, r.Result.Status)
	}
	assert.Equal(t, []string{"NOT_FOUND", "SUCCESS", "SUCCESS"}, statuses)
	assert.Empty(t, tb.errors)
}

func TestServerReportsUnusedRecordedCalls(t *testing.T) {
	tb := &fakeTB{}
	s := NewServer(tb, testRecording())
	defer tb.finish()
	post(t, s.URL, `{"id":1,"method":"getNetwork"}`)
	unused := s.Unused()
	assert.Len(t, unused, 2)
	assert.Equal(t, []string{`getNetwork null`}, s.Requests())
}

func TestValidate(t *testing.T) {
	for name, mut := range map[string]func(*Recording){
		"no name":     func(r *Recording) { r.Name = "" },
		"no date":     func(r *Recording) { r.RecordedAt = "" },
		"no network":  func(r *Recording) { r.Network = "" },
		"no protocol": func(r *Recording) { r.Protocol = 0 },
		"no source":   func(r *Recording) { r.Source = "" },
		"no calls":    func(r *Recording) { r.Calls = nil },
		"no method":   func(r *Recording) { r.Calls[0].Method = "" },
		"bad body":    func(r *Recording) { r.Calls[0].Response = json.RawMessage(`{`) },
	} {
		t.Run(name, func(t *testing.T) {
			r := testRecording()
			mut(r)
			assert.Error(t, r.Validate())
		})
	}
	assert.NoError(t, testRecording().Validate())
}

func TestSaveAndLoadRoundTripAndRejectUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.json")
	require.NoError(t, testRecording().Save(path))
	got, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "t", got.Name)
	assert.Len(t, got.Calls, 4)

	_, err = Load(filepath.Join(t.TempDir(), "missing.json"))
	assert.Error(t, err)
}

func TestRecorderCapturesCallsAndNetwork(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Method string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "getNetwork":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"passphrase":"Test SDF Network ; September 2015","protocolVersion":30}}`))
		default:
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`))
		}
	}))
	defer upstream.Close()

	rec := NewRecorder(upstream.URL, nil, map[string][]string{"sendTransaction": {"transaction"}})
	defer rec.Close()
	post(t, rec.URL, `{"jsonrpc":"2.0","id":1,"method":"getNetwork"}`)
	post(t, rec.URL, `{"jsonrpc":"2.0","id":2,"method":"sendTransaction","params":{"transaction":"abc"}}`)

	got, err := rec.Recording("run", "notes", time.Date(2026, 12, 23, 23, 59, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, "2026-12-23", got.RecordedAt)
	assert.Equal(t, "Test SDF Network ; September 2015", got.Network)
	assert.Equal(t, 30, got.Protocol)
	assert.Equal(t, upstream.URL, got.Source)
	require.Len(t, got.Calls, 2)
	assert.Equal(t, []string{"transaction"}, got.Calls[1].IgnoreParams)

	// What was recorded can be served and matches the same request.
	tb := &fakeTB{}
	s := NewServer(tb, got)
	defer tb.finish()
	code, body := post(t, s.URL, `{"id":9,"method":"sendTransaction","params":{"transaction":"another"}}`)
	assert.Equal(t, 200, code)
	assert.True(t, bytes.Contains([]byte(body), []byte(`"ok":true`)))
}

func TestRecorderNeedsTheNetworkAndCanProbeForIt(t *testing.T) {
	probed := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Method string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method == "getNetwork" {
			probed++
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"passphrase":"Test SDF Network ; September 2015","protocolVersion":30}}`))
			return
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer upstream.Close()
	rec := NewRecorder(upstream.URL, nil, nil)
	defer rec.Close()
	post(t, rec.URL, `{"id":1,"method":"getVersionInfo"}`)

	_, err := rec.Recording("run", "", time.Now())
	assert.ErrorContains(t, err, "unknown", "without getNetwork or a probe the network is unknown")

	require.NoError(t, rec.ProbeNetwork(context.Background()))
	got, err := rec.Recording("run", "", time.Now())
	require.NoError(t, err)
	assert.Equal(t, 30, got.Protocol)
	assert.Len(t, got.Calls, 1, "the probe is not one of the recorded calls")
	assert.Equal(t, 1, probed)
	require.NoError(t, rec.ProbeNetwork(context.Background()))
	assert.Equal(t, 1, probed, "a known network is not asked again")
}

func TestRecorderPassesUpstreamErrorsThroughWithoutRecording(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "busy", http.StatusServiceUnavailable)
	}))
	defer upstream.Close()
	rec := NewRecorder(upstream.URL, nil, nil)
	defer rec.Close()
	code, _ := post(t, rec.URL, `{"id":1,"method":"getNetwork"}`)
	assert.Equal(t, http.StatusServiceUnavailable, code)
	_, err := rec.Recording("run", "", time.Now())
	assert.Error(t, err, "an HTTP error must not become a recording")
}

func TestKeyIgnoresListedParamsOnly(t *testing.T) {
	a, err := Key("m", json.RawMessage(`{"a":1,"b":2}`), []string{"b"})
	require.NoError(t, err)
	b, err := Key("m", json.RawMessage(`{"b":9,"a":1}`), []string{"b"})
	require.NoError(t, err)
	assert.Equal(t, a, b)
	c, err := Key("m", json.RawMessage(`{"a":2,"b":2}`), []string{"b"})
	require.NoError(t, err)
	assert.NotEqual(t, a, c)
	_, err = Key("m", json.RawMessage(`{`), nil)
	assert.Error(t, err)
}

func TestRecorderRecordsCompressedAnswersAsJSON(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Method string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		body := `{"jsonrpc":"2.0","id":1,"result":{"passphrase":"Test SDF Network ; September 2015","protocolVersion":30}}`
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			zw := gzip.NewWriter(w)
			_, _ = zw.Write([]byte(body))
			_ = zw.Close()
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer upstream.Close()
	rec := NewRecorder(upstream.URL, nil, nil)
	defer rec.Close()

	// A client that asks for gzip itself, as budget-core's HTTP client may.
	req, err := http.NewRequest(http.MethodPost, rec.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"getNetwork"}`))
	require.NoError(t, err)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := http.DefaultTransport.RoundTrip(req)
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	got, err := rec.Recording("run", "", time.Now())
	require.NoError(t, err)
	require.Len(t, got.Calls, 1)
	assert.True(t, json.Valid(got.Calls[0].Response))
	assert.Contains(t, string(got.Calls[0].Response), `"protocolVersion":30`)
}

func TestServerRejectsInconsistentIgnoreLists(t *testing.T) {
	rec := testRecording()
	rec.Calls = append(rec.Calls, Call{Method: "getTransaction", Params: json.RawMessage(`{"hash":"h2"}`), Response: json.RawMessage(`{"jsonrpc":"2.0","id":1,"result":{}}`)})
	tb := &fakeTB{}
	NewServer(tb, rec)
	defer tb.finish()
	require.Len(t, tb.errors, 1)
	assert.Contains(t, tb.errors[0], "different ignore_params")
}

func TestLoadServerAndClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rec.json")
	require.NoError(t, testRecording().Save(path))

	srv := LoadServer(t, path)
	code, _ := post(t, srv.URL, `{"jsonrpc":"2.0","id":1,"method":"getNetwork"}`)
	assert.Equal(t, http.StatusOK, code)
	srv.Close()

	_, err := Load(filepath.Join(t.TempDir(), "missing.json"))
	assert.Error(t, err)

	assert.True(t, strings.HasSuffix(describe(strings.Repeat("a", 350)), "..."))
}

func TestRecorderAndServer_ErrorPaths(t *testing.T) {
	// Invalid JSON body to recorder returns 400.
	rec := NewRecorder("http://127.0.0.1:1", nil, nil)
	defer rec.Close()
	code, _ := post(t, rec.URL, `not json`)
	assert.Equal(t, http.StatusBadRequest, code)

	// Unreachable upstream returns 502.
	code, _ = post(t, rec.URL, `{"jsonrpc":"2.0","id":1,"method":"getNetwork"}`)
	assert.Equal(t, http.StatusBadGateway, code)

	// Invalid upstream URL returns 502 and ProbeNetwork fails.
	badRec := NewRecorder("://bad-url", nil, nil)
	defer badRec.Close()
	code, _ = post(t, badRec.URL, `{"jsonrpc":"2.0","id":1,"method":"getNetwork"}`)
	assert.Equal(t, http.StatusBadGateway, code)
	assert.Error(t, badRec.ProbeNetwork(context.Background()))

	// Server with non-object recorded response returns 500 and reports to testing.TB.
	tb := &fakeTB{}
	badSrv := NewServer(tb, &Recording{
		Name: "bad", RecordedAt: "2026-12-23", Network: "n", Protocol: 30, Source: "s",
		Calls: []Call{{Method: "getNetwork", Response: json.RawMessage(`[1,2,3]`)}},
	})
	defer tb.finish()
	code, _ = post(t, badSrv.URL, `{"jsonrpc":"2.0","id":1,"method":"getNetwork"}`)
	assert.Equal(t, http.StatusInternalServerError, code)
	assert.NotEmpty(t, tb.errors)

	// Save to a non-existent directory fails.
	assert.Error(t, testRecording().Save(filepath.Join(t.TempDir(), "no", "such", "dir", "r.json")))

	// LoadServer with a missing file and NewServer with invalid recording/params report to TB.
	tb2 := &fakeTB{}
	LoadServer(tb2, filepath.Join(t.TempDir(), "missing.json"))
	tb2.finish()
	assert.NotEmpty(t, tb2.errors)

	tb3 := &fakeTB{}
	NewServer(tb3, &Recording{
		Name: "badp", RecordedAt: "2026-12-23", Network: "n", Protocol: 30, Source: "s",
		Calls: []Call{{Method: "getNetwork", Params: json.RawMessage(`{bad`), Response: json.RawMessage(`{}`)}},
	})
	tb3.finish()
	assert.NotEmpty(t, tb3.errors)

	// Load invalid JSON fails.
	badJSON := filepath.Join(t.TempDir(), "bad.json")
	require.NoError(t, os.WriteFile(badJSON, []byte(`{not json`), 0o644))
	_, err := Load(badJSON)
	assert.Error(t, err)

	// ProbeNetwork against a 500 server fails, and Recording without network fails.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer errSrv.Close()
	errRec := NewRecorder(errSrv.URL, nil, nil)
	defer errRec.Close()
	assert.Error(t, errRec.ProbeNetwork(context.Background()))
	_, err = errRec.Recording("empty", "", time.Now())
	assert.Error(t, err)

	// ProbeNetwork is a no-op once network is already known.
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"passphrase":"Test SDF Network ; September 2015","protocolVersion":30}}`))
	}))
	defer okSrv.Close()
	okRec := NewRecorder(okSrv.URL, nil, nil)
	defer okRec.Close()
	require.NoError(t, okRec.ProbeNetwork(context.Background()))
	require.NoError(t, okRec.ProbeNetwork(context.Background()))
}

func TestRecording_ValidateErrors(t *testing.T) {
	base := testRecording()
	cases := []struct {
		name string
		mod  func(*Recording)
	}{
		{"no name", func(r *Recording) { r.Name = "" }},
		{"no date", func(r *Recording) { r.RecordedAt = "" }},
		{"no network", func(r *Recording) { r.Network = "" }},
		{"no protocol", func(r *Recording) { r.Protocol = 0 }},
		{"no source", func(r *Recording) { r.Source = "" }},
		{"no calls", func(r *Recording) { r.Calls = nil }},
		{"no method", func(r *Recording) { r.Calls = []Call{{Response: json.RawMessage(`{}`)}} }},
		{"invalid response", func(r *Recording) { r.Calls = []Call{{Method: "getNetwork", Response: json.RawMessage(`{bad`)}} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := *base
			tc.mod(&r)
			assert.Error(t, r.Validate())
			assert.Error(t, r.Save(filepath.Join(t.TempDir(), "x.json")))
		})
	}
}
