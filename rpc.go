package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// JSONRPCRequest represents a standard JSON-RPC 2.0 request
type JSONRPCRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      int         `json:"id"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params"`
}

// SimulateTransactionResponse represents the Soroban RPC response structure
type SimulateTransactionResponse struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Result  struct {
		// Cost is only returned by older RPC versions; current stellar-rpc omits it.
		Cost *struct {
			CPUInstructions string `json:"cpuInsns"`
			MemoryBytes     string `json:"memBytes"`
		} `json:"cost,omitempty"`
		Results []struct {
			Auth []string `json:"auth"` // base64 SorobanAuthorizationEntry XDR
			XDR  string   `json:"xdr"`
		} `json:"results"`
		TransactionData string `json:"transactionData"`
		MinResourceFee  string `json:"minResourceFee"`
		// LatestLedger is the ledger the simulation ran against.
		LatestLedger int64 `json:"latestLedger"`
		// Error is set when the simulation itself failed (e.g. a contract panic).
		Error string `json:"error"`
	} `json:"result,omitempty"`
	Error *rpcError `json:"error,omitempty"`
}

// defaultRPCTimeout bounds a single RPC round trip when --rpc-timeout is not given.
const defaultRPCTimeout = 30 * time.Second

// defaultRetryBase and defaultRetryMax bound the wait between retries of one RPC request.
const (
	defaultRetryBase = time.Second
	defaultRetryMax  = 30 * time.Second
)

// rpcConfig is the HTTP client and retry setting of one run. It is a value passed down to
// every RPC call; there is no global state.
type rpcConfig struct {
	Client    *http.Client
	Retries   int
	RetryBase time.Duration
	RetryMax  time.Duration
	Stderr    io.Writer
}

func (c rpcConfig) httpClient() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: defaultRPCTimeout}
}

func (c rpcConfig) retryBase() time.Duration {
	if c.RetryBase > 0 {
		return c.RetryBase
	}
	return defaultRetryBase
}

func (c rpcConfig) retryMax() time.Duration {
	if c.RetryMax > 0 {
		return c.RetryMax
	}
	return defaultRetryMax
}

// maxResponseBytes bounds how much of one RPC response is read, so an RPC that streams without end
// cannot exhaust the runner's memory before the timeout. Real responses are a few kilobytes
// (testdata/simulate_*.json, getledgerentries_config.json).
const maxResponseBytes int64 = 16 << 20

// redactURL returns only the scheme and host of an RPC URL, for messages. Providers put API keys
// in the userinfo, path or query, and stderr often ends up in public CI logs.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "[invalid URL]"
	}
	return u.Scheme + "://" + u.Host
}

// hideURL replaces the full URL that net/http puts in its errors with the redacted one.
func hideURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		ue.URL = redactURL(ue.URL)
	}
	return err
}

// requestID is the id of every request core sends; a response must carry it back.
const requestID = 1

// httpStatusError is a non-200 response. Retry-After is kept so a 429 can wait as asked.
type httpStatusError struct {
	Code          int
	Snippet       string
	RetryAfter    time.Duration
	HasRetryAfter bool
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("rpc returned HTTP %d: %s", e.Code, e.Snippet)
}

// rpcTransportError is a failure from client.Do (a dropped connection, timeout or DNS error).
type rpcTransportError struct{ err error }

func (e *rpcTransportError) Error() string { return e.err.Error() }
func (e *rpcTransportError) Unwrap() error { return e.err }

// parseRetryAfter reads a Retry-After header: seconds or an HTTP date. A value in the past
// means no wait. A timeout or unreadable value reports ok=false.
func parseRetryAfter(value string, now time.Time) (time.Duration, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(value); err == nil {
		if secs < 0 {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	when, err := http.ParseTime(value)
	if err != nil {
		return 0, false
	}
	if !when.After(now) {
		return 0, true
	}
	return when.Sub(now), true
}

// isRetryable reports whether err is a transient failure that repeating a read-only request can
// fix: a network error from client.Do or HTTP 429, 502, 503 or 504. A cancelled or expired
// context, any other status, a JSON-RPC error, a simulation error and a decode error are not
// retried.
func isRetryable(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var te *rpcTransportError
	if errors.As(err, &te) {
		return true
	}
	var se *httpStatusError
	if errors.As(err, &se) {
		switch se.Code {
		case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return true
		}
	}
	return false
}

// retryDelay is the wait before the next attempt: exponential from RetryBase, capped at RetryMax,
// or the Retry-After header on a 429, also capped.
func retryDelay(cfg rpcConfig, attempt int, err error) time.Duration {
	limit := cfg.retryMax()
	var se *httpStatusError
	if errors.As(err, &se) && se.HasRetryAfter {
		return min(max(se.RetryAfter, 0), limit)
	}
	d := cfg.retryBase()
	for i := 0; i < attempt; i++ {
		if d >= limit/2 {
			return limit
		}
		d *= 2
	}
	return min(d, limit)
}

// postJSONRPC sends one JSON-RPC request and returns the response body. A non-200 status is an
// error, and so is a body that does not answer this request (checkEnvelope), so every method
// core calls gets the same check. Decoding the result, including any JSON-RPC error, is left to
// the caller. Errors name the method and the RPC's host, never the rest of the URL. Transient
// failures are retried up to cfg.Retries times; each retry prints one line to cfg.Stderr.
func postJSONRPC(ctx context.Context, cfg rpcConfig, rpcURL, method string, params interface{}) ([]byte, error) {
	var body []byte
	var err error
	for attempt := 0; ; attempt++ {
		body, err = postRaw(ctx, cfg, rpcURL, method, params)
		if err == nil {
			break
		}
		if attempt >= cfg.Retries || !isRetryable(ctx, err) {
			return nil, fmt.Errorf("%s: %w", method, err)
		}
		wait := retryDelay(cfg, attempt, err)
		if cfg.Stderr != nil {
			fmt.Fprintf(cfg.Stderr, "RPC %s failed (attempt %d of %d): %v; retrying in %s\n", method, attempt+1, cfg.Retries+1, err, wait)
		}
		if err := sleep(ctx, wait); err != nil {
			return nil, fmt.Errorf("%s: %w", method, err)
		}
	}
	if err := checkEnvelope(body); err != nil {
		return nil, fmt.Errorf("%s: unusable response from %s: %w", method, rpcHost(rpcURL), err)
	}
	return body, nil
}

// rpcHost returns the host of an RPC URL, for messages.
func rpcHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "[invalid URL]"
	}
	return u.Host
}

// checkEnvelope verifies that body is a complete JSON-RPC 2.0 response to the request with
// requestID, carrying a result or an error. It says nothing about the result's contents.
func checkEnvelope(body []byte) error {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return errors.New("the response body is empty")
	}
	if trimmed[0] == '<' {
		return fmt.Errorf("the response is an HTML page, not JSON (a proxy, gateway or wrong URL): %s", bodySnippet(body))
	}
	var env struct {
		JSONRPC *string         `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  json.RawMessage `json:"result"`
		Error   json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		var syn *json.SyntaxError
		if errors.As(err, &syn) && strings.Contains(syn.Error(), "unexpected end") {
			return fmt.Errorf("the response is cut off in the middle (%d bytes received): %s", len(trimmed), bodySnippet(body))
		}
		return fmt.Errorf("the response is not a JSON-RPC object (%v): %s", err, bodySnippet(body))
	}
	hasResult := len(env.Result) > 0 && string(env.Result) != "null"
	hasError := len(env.Error) > 0 && string(env.Error) != "null"
	if env.JSONRPC == nil || *env.JSONRPC != "2.0" {
		got := "missing"
		if env.JSONRPC != nil {
			got = strconv.Quote(truncate(*env.JSONRPC, 20))
		}
		return fmt.Errorf("jsonrpc version is %s, expected \"2.0\": %s", got, bodySnippet(body))
	}
	// A server that cannot read the request answers an error with a null id.
	if string(env.ID) != strconv.Itoa(requestID) && !(hasError && (len(env.ID) == 0 || string(env.ID) == "null")) {
		got := "missing"
		if len(env.ID) > 0 {
			got = truncate(string(env.ID), 20)
		}
		return fmt.Errorf("the response has id %s, but the request had id %d, so it answers another request: %s", got, requestID, bodySnippet(body))
	}
	if !hasResult && !hasError {
		return fmt.Errorf("the response has neither a result nor an error: %s", bodySnippet(body))
	}
	return nil
}

// postRaw sends one JSON-RPC request and returns the response body, or an error for a transport
// problem or a status other than 200.
func postRaw(ctx context.Context, cfg rpcConfig, rpcURL, method string, params interface{}) ([]byte, error) {
	payload, err := json.Marshal(JSONRPCRequest{JSONRPC: "2.0", ID: requestID, Method: method, Params: params})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rpcURL, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("failed to build request: %w", hideURL(err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := cfg.httpClient().Do(req)
	if err != nil {
		return nil, &rpcTransportError{fmt.Errorf("rpc post failed: %w", hideURL(err))}
	}
	defer resp.Body.Close()

	// One byte past the limit tells a response that is too large from one that fits exactly.
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}
	if int64(len(bodyBytes)) > maxResponseBytes {
		return nil, fmt.Errorf("rpc response is larger than %d bytes", maxResponseBytes)
	}

	// A proxy or rate limiter can answer with an HTML page; report the status, not a JSON error.
	if resp.StatusCode != http.StatusOK {
		se := &httpStatusError{Code: resp.StatusCode, Snippet: bodySnippet(bodyBytes)}
		if resp.StatusCode == http.StatusTooManyRequests {
			se.RetryAfter, se.HasRetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
		}
		return nil, se
	}
	return bodyBytes, nil
}

// rpcError is the JSON-RPC error object.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("rpc returned error: %d %s", e.Code, e.Message)
}

// SimulateTransaction hits a Soroban RPC node to estimate resources for an XDR transaction envelope
func SimulateTransaction(ctx context.Context, cfg rpcConfig, rpcURL string, txXDR string) (*SimulateTransactionResponse, error) {
	return simulateTransaction(ctx, cfg, rpcURL, txXDR, 0)
}

// simulateTransaction calls simulateTransaction, passing resourceConfig.instructionLeeway when leeway > 0.
func simulateTransaction(ctx context.Context, cfg rpcConfig, rpcURL string, txXDR string, leeway int64) (*SimulateTransactionResponse, error) {
	params := map[string]interface{}{"transaction": txXDR}
	if leeway > 0 {
		params["resourceConfig"] = map[string]int64{"instructionLeeway": leeway}
	}

	bodyBytes, err := postJSONRPC(ctx, cfg, rpcURL, "simulateTransaction", params)
	if err != nil {
		return nil, err
	}

	var simResp SimulateTransactionResponse
	if err := json.Unmarshal(bodyBytes, &simResp); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	if simResp.Error != nil {
		return nil, simResp.Error
	}

	if simResp.Result.Error != "" {
		return nil, fmt.Errorf("simulation failed: %s", simResp.Result.Error)
	}

	// Fields core relies on must be present: a missing one would otherwise count as zero.
	var missing []string
	if simResp.Result.TransactionData == "" {
		missing = append(missing, "transactionData")
	}
	if simResp.Result.MinResourceFee == "" {
		missing = append(missing, "minResourceFee")
	}
	if simResp.Result.LatestLedger <= 0 {
		missing = append(missing, "latestLedger")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("simulateTransaction: the response from %s lacks result.%s: %s",
			rpcHost(rpcURL), strings.Join(missing, ", result."), bodySnippet(bodyBytes))
	}

	return &simResp, nil
}

// bodySnippet returns the start of a response body on one line, for error messages.
func bodySnippet(b []byte) string {
	const maxRunes = 200
	s := strings.Join(strings.Fields(string(b)), " ")
	if s == "" {
		return "(empty body)"
	}
	if r := []rune(s); len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return s
}

// Resources holds the resource figures declared in a simulation's SorobanTransactionData.
type Resources struct {
	CPUInstructions int64
	ReadBytes       int64
	WriteBytes      int64
	// Footprint sizes. Since protocol 23, reads of live contract storage are not charged as
	// DiskReadBytes, so entry counts are the only signal for added contract-storage access.
	ReadEntries  int64 // every footprint entry (read-only and read-write)
	WriteEntries int64 // read-write footprint entries
	// Footprint entries the transaction would restore from the archive. Since protocol 23 a
	// simulation restores archived entries automatically, and its figures include that work.
	ArchivedEntries int64
}

// ParseTransactionData decodes the base64 SorobanTransactionData XDR returned by simulateTransaction.
func ParseTransactionData(b64 string) (Resources, error) {
	if b64 == "" {
		return Resources{}, fmt.Errorf("simulation returned no transactionData")
	}

	var txData xdr.SorobanTransactionData
	if err := xdr.SafeUnmarshalBase64(b64, &txData); err != nil {
		return Resources{}, fmt.Errorf("failed to decode transactionData XDR: %w", err)
	}

	var archived int64
	if ext, ok := txData.Ext.GetResourceExt(); ok {
		archived = int64(len(ext.ArchivedSorobanEntries))
	}

	footprint := txData.Resources.Footprint
	return Resources{
		CPUInstructions: int64(txData.Resources.Instructions),
		ReadBytes:       int64(txData.Resources.DiskReadBytes),
		WriteBytes:      int64(txData.Resources.WriteBytes),
		ReadEntries:     int64(len(footprint.ReadOnly) + len(footprint.ReadWrite)),
		WriteEntries:    int64(len(footprint.ReadWrite)),
		ArchivedEntries: archived,
	}, nil
}

// The RPC declares instructions as simulated usage plus max(instructionLeeway, a provider-configured
// minimum pad; 50,000 on soroban-testnet). Simulating with two leeways above that pad makes the
// declared value exactly usage+leeway, so the pad can be removed without knowing its size. The
// simulation uses slightly more than an executed call (0.45%-1.14% in testnet checks; SCHEMA.md).
const (
	measureLeewayLow  int64 = 1_000_000
	measureLeewayHigh int64 = 2_000_000
)

// measureAttempts bounds how often MeasureResources repeats the pair of simulations when a ledger
// closed between them. A contract whose cost depends on the ledger (sequence, timestamp) then
// declares a different usage in each simulation, and the pad cannot be removed from the pair.
const measureAttempts = 3

// MeasureResources simulates txXDR twice with known instruction leeways and returns the CPU
// instructions the simulation used, with read/write bytes as declared by the RPC. The first simulation's
// response is also returned for callers that need other fields from it.
func MeasureResources(ctx context.Context, cfg rpcConfig, rpcURL string, txXDR string) (Resources, *SimulateTransactionResponse, error) {
	for attempt := 1; ; attempt++ {
		lowResp, err := simulateTransaction(ctx, cfg, rpcURL, txXDR, measureLeewayLow)
		if err != nil {
			return Resources{}, nil, err
		}
		low, err := ParseTransactionData(lowResp.Result.TransactionData)
		if err != nil {
			return Resources{}, nil, err
		}

		// The figures would include the restore, so they are not the cost of the call. Comparing them
		// would report a regression that the code did not cause, or hide one as a saved baseline.
		if low.ArchivedEntries > 0 {
			return Resources{}, nil, fmt.Errorf(
				"cannot measure the call alone: the simulation restores archived ledger entries (%d), and its cost includes that; restore the contract and its wasm and extend their TTL (stellar contract restore, stellar contract extend), or redeploy, then measure again",
				low.ArchivedEntries)
		}

		highResp, err := simulateTransaction(ctx, cfg, rpcURL, txXDR, measureLeewayHigh)
		if err != nil {
			return Resources{}, nil, err
		}
		high, err := ParseTransactionData(highResp.Result.TransactionData)
		if err != nil {
			return Resources{}, nil, err
		}

		if high.CPUInstructions-low.CPUInstructions == measureLeewayHigh-measureLeewayLow {
			low.CPUInstructions -= measureLeewayLow
			return low, lowResp, nil
		}
		// A ledger closed between the two simulations: they measured different states, so the pair
		// says nothing about the pad. Simulate both again.
		changed := lowResp.Result.LatestLedger != highResp.Result.LatestLedger
		if changed && attempt < measureAttempts {
			continue
		}
		// On one ledger, the leeway did not add exactly: the RPC pads differently than assumed (e.g.
		// its minimum pad exceeds measureLeewayLow), and subtracting the leeway would be wrong.
		if !changed {
			return Resources{}, nil, fmt.Errorf(
				"cannot measure exact CPU instructions: declared %d with leeway %d and %d with leeway %d",
				low.CPUInstructions, measureLeewayLow, high.CPUInstructions, measureLeewayHigh)
		}
		return Resources{}, nil, fmt.Errorf(
			"cannot measure exact CPU instructions: a ledger closed between the two simulations in each of %d attempts, and the call's cost changed with it (declared %d at ledger %d with leeway %d, %d at ledger %d with leeway %d)",
			measureAttempts, low.CPUInstructions, lowResp.Result.LatestLedger, measureLeewayLow, high.CPUInstructions, highResp.Result.LatestLedger, measureLeewayHigh)
	}
}

// parseOptionalInt parses a numeric string, returning nil when the value is absent.
func parseOptionalInt(s string) (*int64, error) {
	if s == "" {
		return nil, nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return nil, err
	}
	return &v, nil
}
