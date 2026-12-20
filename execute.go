package main

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// secretKeyEnv holds the secret key --execute signs with. It is not a flag, so the key stays out
// of process listings and out of CI logs that print the command line.
const secretKeyEnv = "BUDGET_GATE_SECRET_KEY"

// minInclusionFee is the network's minimum base fee in stroops, and the default inclusion fee.
// The inclusion fee is paid on top of the resource fee from the simulation.
const minInclusionFee = 100

// maxTxFee is the largest fee a transaction can carry: the fee field is a uint32 of stroops.
const maxTxFee = math.MaxUint32

const stroopsPerXLM = 10_000_000

// formatStroops renders whole stroops with their value in XLM, using integers only.
func formatStroops(s int64) string {
	sign := ""
	if s < 0 {
		sign, s = "-", -s
	}
	return fmt.Sprintf("%s%d stroops (%s%d.%07d XLM)", sign, s, sign, s/stroopsPerXLM, s%stroopsPerXLM)
}

// feeBudget tracks the stroops a run may still spend (--max-total-fee). It is created per run.
type feeBudget struct {
	Limit   int64
	Spent   int64
	Stopped bool // a call did not fit, so no later call runs
}

// executeTimeBound bounds how long a submitted transaction stays valid. A fixture's own time
// bounds are replaced, since a fixture built minutes earlier may already have expired.
const executeTimeBound = 5 * time.Minute

// defaultExecuteTimeout is how long --execute waits for each call to be applied unless told otherwise.
const defaultExecuteTimeout = 90 * time.Second

// Executor submits fixture calls to the network after they have been measured.
type Executor struct {
	RPCURL     string
	Passphrase string
	Key        *keypair.Full
	// AuthKeys sign the authorization entries of other accounts, by address (see authsign.go).
	AuthKeys map[string]*keypair.Full
	// PollInterval is the wait between getTransaction calls; Timeout bounds the wait for one
	// transaction to be applied. Testnet closes a ledger about every 5 seconds.
	PollInterval time.Duration
	Timeout      time.Duration
	// OnSubmit, when set, is called with the call's name and full transaction hash as soon as the
	// network has accepted the transaction, before the wait for its result starts.
	OnSubmit func(name, hash string)
	// OnWait, when set, is called when the wait for the transaction's result starts.
	OnWait func(name, hash string)
	// InclusionFee is the fee in stroops added to each call's resource fee; 0 means minInclusionFee.
	InclusionFee int64
	// Budget, when set with a Limit, stops the run before a call that could exceed it.
	Budget *feeBudget
}

func (e Executor) inclusion() int64 {
	if e.InclusionFee == 0 {
		return minInclusionFee
	}
	return e.InclusionFee
}

// The three ways a wait for a transaction can end without a result. Each has its own message, since
// the user has to do something different in each case.
var (
	errNotFoundYet = errors.New("not found yet")
	errExpired     = errors.New("expired")
	errRPCSilent   = errors.New("the RPC did not answer")
)

// maxPollFactor caps the pause between two getTransaction calls at this many PollIntervals.
const maxPollFactor = 5

// nextPollInterval returns the pause after cur: it grows by half each time, up to maxPollFactor
// times the base interval. With a 1 second base that is 1, 1.5, 2.25, 3.4, 5, 5, ... seconds, so a
// transaction that lands in the next ledger (about 5 seconds on testnet) is seen within a second or
// two, and a long wait costs one request every 5 seconds, not one a second.
func nextPollInterval(cur, base time.Duration) time.Duration {
	return min(cur*3/2, base*maxPollFactor)
}

// ExecResult is the outcome of executing one fixture call.
type ExecResult struct {
	Name string
	// Exactly one of Ran, Failure and NotRun describes the outcome.
	Ran     bool
	Failure string // why the network rejected the call while applying it
	NotRun  string // why the call was not submitted
	TxHash  string
	Status  string // the network's status for the transaction (SUCCESS or FAILED); empty if not applied
	// MaxFee is the highest fee offered for the call, in stroops; FeeCharged is what the network
	// charged, known when the result could be decoded.
	MaxFee     int64
	FeeCharged int64
	FeeKnown   bool
	// What the network reported for the executed call, nil when it reported nothing, and the CPU
	// measured by simulation, set by the caller. For display only.
	ExecutedCPU    *int64
	ExecutedMemory *int64
	SimulatedCPU   int64
}

// Failed reports whether the call was submitted and failed.
func (r ExecResult) Failed() bool { return r.Failure != "" }

// Execute simulates the fixture's call again on the current ledger state, signs it with the
// executor's key and submits it, then waits for the result. An error means the call could not be
// tried (RPC, sequence or submission problems); a call the network applied and failed is a result.
func (e Executor) Execute(ctx context.Context, f FixtureEntry) (ExecResult, error) {
	res := ExecResult{Name: f.Name}
	if e.Budget != nil && e.Budget.Stopped {
		res.NotRun = "an earlier call stopped the run at --max-total-fee"
		return res, nil
	}

	var env xdr.TransactionEnvelope
	if err := xdr.SafeUnmarshalBase64(f.XDR, &env); err != nil {
		return res, fmt.Errorf("failed to decode the fixture's transaction: %w", err)
	}
	if env.Type != xdr.EnvelopeTypeEnvelopeTypeTx || env.V1 == nil {
		return res, fmt.Errorf("the fixture's transaction is not a v1 transaction envelope")
	}
	tx := env.V1.Tx
	if len(tx.Operations) != 1 || tx.Operations[0].Body.InvokeHostFunctionOp == nil {
		return res, fmt.Errorf("the fixture's transaction must have exactly one InvokeHostFunction operation")
	}
	source := tx.SourceAccount.ToAccountId()
	if addr := source.Address(); addr != e.Key.Address() {
		return res, fmt.Errorf("the fixture's transaction is from %s, but %s is the key for %s", addr, secretKeyEnv, e.Key.Address())
	}

	seq, balance, err := accountState(ctx, e.RPCURL, source)
	if err != nil {
		return res, err
	}

	// Simulate without the fixture's resources and auth, so both come from the current state.
	op := tx.Operations[0]
	invoke := *op.Body.InvokeHostFunctionOp
	invoke.Auth = nil
	op.Body.InvokeHostFunctionOp = &invoke
	op.SourceAccount = nil
	tx.Operations = []xdr.Operation{op}
	tx.SeqNum = xdr.SequenceNumber(seq + 1)
	tx.Fee = xdr.Uint32(e.inclusion())
	tx.Ext = xdr.TransactionExt{V: 0}
	expires := time.Now().Add(executeTimeBound)
	tx.Cond = xdr.NewPreconditionsWithTimeBounds(&xdr.TimeBounds{
		MinTime: 0,
		MaxTime: xdr.TimePoint(expires.Unix()),
	})
	draft, err := xdr.MarshalBase64(xdr.TransactionEnvelope{Type: xdr.EnvelopeTypeEnvelopeTypeTx, V1: &xdr.TransactionV1Envelope{Tx: tx}})
	if err != nil {
		return res, fmt.Errorf("failed to encode the transaction: %w", err)
	}
	sim, err := SimulateTransaction(ctx, e.RPCURL, draft)
	if err != nil {
		return res, fmt.Errorf("simulating before execution: %w", err)
	}

	if len(sim.Result.Results) != 1 {
		return res, fmt.Errorf("simulation returned %d results, expected 1", len(sim.Result.Results))
	}
	for _, a := range sim.Result.Results[0].Auth {
		var entry xdr.SorobanAuthorizationEntry
		if err := xdr.SafeUnmarshalBase64(a, &entry); err != nil {
			return res, fmt.Errorf("failed to decode an auth entry: %w", err)
		}
		invoke.Auth = append(invoke.Auth, entry)
	}
	// Only the source account's authorization is covered by the transaction signature.
	signedAuth, missing, err := e.signAuth(invoke.Auth, sim.Result.LatestLedger)
	if err != nil {
		return res, err
	}
	if len(missing) > 0 {
		res.NotRun = "needs a signature from " + strings.Join(missing, ", ")
		return res, nil
	}
	if signedAuth > 0 {
		// The first simulation only recorded what must be signed. Verifying the signatures costs
		// resources too, so the ones to submit come from a simulation of the signed entries.
		draft, err := xdr.MarshalBase64(xdr.TransactionEnvelope{Type: xdr.EnvelopeTypeEnvelopeTypeTx, V1: &xdr.TransactionV1Envelope{Tx: tx}})
		if err != nil {
			return res, fmt.Errorf("failed to encode the transaction: %w", err)
		}
		if sim, err = SimulateTransaction(ctx, e.RPCURL, draft); err != nil {
			return res, fmt.Errorf("simulating with the signed authorization: %w", err)
		}
	}

	var txData xdr.SorobanTransactionData
	if err := xdr.SafeUnmarshalBase64(sim.Result.TransactionData, &txData); err != nil {
		return res, fmt.Errorf("failed to decode transactionData XDR: %w", err)
	}

	resourceFee, err := strconv.ParseInt(sim.Result.MinResourceFee, 10, 64)
	if err != nil || resourceFee < 0 {
		return res, fmt.Errorf("invalid minResourceFee %q", sim.Result.MinResourceFee)
	}
	if resourceFee > maxTxFee-e.inclusion() {
		return res, fmt.Errorf("resource fee %d plus --inclusion-fee %d does not fit in a transaction fee (at most %d stroops)", resourceFee, e.inclusion(), int64(maxTxFee))
	}
	res.MaxFee = e.inclusion() + resourceFee
	if balance < res.MaxFee {
		return res, insufficientBalance(source.Address(), balance, res.MaxFee, resourceFee, e.inclusion())
	}
	if b := e.Budget; b != nil && b.Limit > 0 && b.Spent+res.MaxFee > b.Limit {
		b.Stopped = true
		res.NotRun = fmt.Sprintf("offering up to %s would take the run past --max-total-fee %s (%s spent so far)",
			formatStroops(res.MaxFee), formatStroops(b.Limit), formatStroops(b.Spent))
		return res, nil
	}
	tx.Fee = xdr.Uint32(res.MaxFee)
	tx.Ext = xdr.TransactionExt{V: 1, SorobanData: &txData}
	env = xdr.TransactionEnvelope{Type: xdr.EnvelopeTypeEnvelopeTypeTx, V1: &xdr.TransactionV1Envelope{Tx: tx}}

	hash, err := network.HashTransactionInEnvelope(env, e.Passphrase)
	if err != nil {
		return res, fmt.Errorf("failed to hash the transaction: %w", err)
	}
	sig, err := e.Key.SignDecorated(hash[:])
	if err != nil {
		return res, fmt.Errorf("failed to sign the transaction: %w", err)
	}
	env.V1.Signatures = []xdr.DecoratedSignature{sig}
	signed, err := xdr.MarshalBase64(env)
	if err != nil {
		return res, fmt.Errorf("failed to encode the signed transaction: %w", err)
	}

	res.TxHash, err = e.send(ctx, signed, balance, res.MaxFee, resourceFee)
	if err != nil {
		return res, err
	}
	// Until the charge is known, a submitted call counts at the most it could cost.
	if e.Budget != nil {
		e.Budget.Spent += res.MaxFee
	}
	if e.OnSubmit != nil {
		e.OnSubmit(f.Name, res.TxHash)
	}
	if e.OnWait != nil {
		e.OnWait(f.Name, res.TxHash)
	}
	got, err := e.wait(ctx, res.TxHash, expires)
	if err != nil {
		return res, err
	}
	res.Status = got.Status
	res.ExecutedCPU = coreMetric(got.DiagnosticEventsXDR, metricCPU)
	res.ExecutedMemory = coreMetric(got.DiagnosticEventsXDR, metricMemory)
	var result xdr.TransactionResult
	if xdr.SafeUnmarshalBase64(got.ResultXDR, &result) == nil {
		res.FeeCharged, res.FeeKnown = int64(result.FeeCharged), true
		if e.Budget != nil {
			e.Budget.Spent += res.FeeCharged - res.MaxFee
		}
	}
	switch got.Status {
	case "SUCCESS":
		res.Ran = true
	case "FAILED":
		res.Failure = describeFailure(got.ResultXDR, got.DiagnosticEventsXDR)
	default:
		return res, fmt.Errorf("transaction %s ended with status %q", res.TxHash, got.Status)
	}
	return res, nil
}

// insufficientBalance explains that the account cannot pay the highest fee the call offers.
func insufficientBalance(address string, balance, maxFee, resourceFee, inclusion int64) error {
	return fmt.Errorf("account %s holds %s, but the call offers up to %s (resource fee %d + --inclusion-fee %d) and needs at least that much; fund the account on testnet or lower --inclusion-fee",
		address, formatStroops(balance), formatStroops(maxFee), resourceFee, inclusion)
}

// accountState reads an account's current sequence number and balance (stroops) with getLedgerEntries.
func accountState(ctx context.Context, rpcURL string, account xdr.AccountId) (int64, int64, error) {
	key, err := xdr.LedgerKey{Type: xdr.LedgerEntryTypeAccount, Account: &xdr.LedgerKeyAccount{AccountId: account}}.MarshalBinaryBase64()
	if err != nil {
		return 0, 0, fmt.Errorf("failed to encode the account key: %w", err)
	}
	body, err := postJSONRPC(ctx, rpcURL, "getLedgerEntries", map[string]interface{}{"keys": []string{key}})
	if err != nil {
		return 0, 0, err
	}
	var resp struct {
		Result struct {
			Entries []struct {
				XDR string `json:"xdr"`
			} `json:"entries"`
		} `json:"result"`
		Error *rpcError `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return 0, 0, fmt.Errorf("failed to decode getLedgerEntries response: %w", err)
	}
	if resp.Error != nil {
		return 0, 0, resp.Error
	}
	if len(resp.Result.Entries) != 1 {
		return 0, 0, fmt.Errorf("account %s not found on the network", account.Address())
	}
	var data xdr.LedgerEntryData
	if err := xdr.SafeUnmarshalBase64(resp.Result.Entries[0].XDR, &data); err != nil {
		return 0, 0, fmt.Errorf("failed to decode the account entry: %w", err)
	}
	if data.Account == nil {
		return 0, 0, fmt.Errorf("ledger entry for %s is not an account", account.Address())
	}
	return int64(data.Account.SeqNum), int64(data.Account.Balance), nil
}

// sendTransaction submits a signed transaction. TRY_AGAIN_LATER is retried until the timeout.
func (e Executor) send(ctx context.Context, signed string, balance, maxFee, resourceFee int64) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, e.Timeout)
	defer cancel()
	// --rpc-retries never retries sendTransaction: a lost response does not mean the transaction
	// was not accepted, and submitting it twice changes ledger state again.
	noRetry := rpcConfigFrom(ctx)
	noRetry.Retries = 0
	sendCtx := withRPCConfig(ctx, noRetry)
	for {
		body, err := postJSONRPC(sendCtx, e.RPCURL, "sendTransaction", map[string]interface{}{"transaction": signed})
		if err != nil {
			return "", err
		}
		var resp struct {
			Result struct {
				Status         string `json:"status"`
				Hash           string `json:"hash"`
				ErrorResultXDR string `json:"errorResultXdr"`
			} `json:"result"`
			Error *rpcError `json:"error"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return "", fmt.Errorf("failed to decode sendTransaction response: %w", err)
		}
		if resp.Error != nil {
			return "", resp.Error
		}
		switch resp.Result.Status {
		case "PENDING", "DUPLICATE":
			return resp.Result.Hash, nil
		case "ERROR":
			// Rejected before it reached a ledger (bad sequence, fee, malformed): a problem with the
			// submission, not with the contract code.
			why := describeFailure(resp.Result.ErrorResultXDR, nil)
			switch {
			case strings.Contains(why, "InsufficientFee"):
				why += fmt.Sprintf("; the fee offered was %s, with --inclusion-fee %d; raise --inclusion-fee", formatStroops(maxFee), e.inclusion())
			case strings.Contains(why, "InsufficientBalance"):
				return "", insufficientBalance(e.Key.Address(), balance, maxFee, resourceFee, e.inclusion())
			}
			return "", fmt.Errorf("the network rejected the transaction: %s", why)
		case "TRY_AGAIN_LATER":
		default:
			return "", fmt.Errorf("sendTransaction returned status %q", resp.Result.Status)
		}
		if err := sleep(ctx, e.PollInterval); err != nil {
			return "", fmt.Errorf("the network kept answering TRY_AGAIN_LATER: %w", err)
		}
	}
}

type txStatus struct {
	Status                string   `json:"status"`
	LatestLedgerCloseTime string   `json:"latestLedgerCloseTime"`
	ResultXDR             string   `json:"resultXdr"`
	DiagnosticEventsXDR   []string `json:"diagnosticEventsXdr"`
}

// wait polls getTransaction until the transaction is applied, the timeout passes, or the network
// shows that the transaction can no longer be applied (expires is its time bound). A request that
// fails while the wait is still running is not the end: the RPC may answer on the next one.
func (e Executor) wait(ctx context.Context, hash string, expires time.Time) (txStatus, error) {
	waitCtx, cancel := context.WithTimeout(ctx, e.Timeout)
	defer cancel()
	interval := e.PollInterval
	var lastErr error
	for {
		if err := sleep(waitCtx, interval); err != nil {
			return txStatus{}, e.waitEnded(ctx, hash, lastErr)
		}
		interval = nextPollInterval(interval, e.PollInterval)
		body, err := postJSONRPC(waitCtx, e.RPCURL, "getTransaction", map[string]interface{}{"hash": hash})
		if err != nil {
			if waitCtx.Err() != nil {
				return txStatus{}, e.waitEnded(ctx, hash, lastErr)
			}
			lastErr = err
			continue
		}
		var resp struct {
			Result txStatus  `json:"result"`
			Error  *rpcError `json:"error"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			lastErr = fmt.Errorf("failed to decode getTransaction response: %w", err)
			continue
		}
		if resp.Error != nil {
			return txStatus{}, fmt.Errorf("transaction %s: %w", hash, resp.Error)
		}
		if resp.Result.Status == "" {
			return txStatus{}, fmt.Errorf("getTransaction response has no status")
		}
		lastErr = nil
		if resp.Result.Status != "NOT_FOUND" {
			return resp.Result, nil
		}
		// The ledger the RPC answered from is later than the time bound, so no later ledger can
		// include the transaction either.
		if closed, err := strconv.ParseInt(resp.Result.LatestLedgerCloseTime, 10, 64); err == nil && closed > expires.Unix() {
			return txStatus{}, fmt.Errorf("transaction %s %w: the network's latest ledger closed at %s, after the transaction's time bound %s, so it will never be applied; submit the call again",
				hash, errExpired, time.Unix(closed, 0).UTC().Format(time.RFC3339), expires.UTC().Format(time.RFC3339))
		}
	}
}

// waitEnded explains why the wait stopped without a result. lastErr is the error of the last
// request when it failed, nil when the RPC answered every time.
func (e Executor) waitEnded(ctx context.Context, hash string, lastErr error) error {
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("interrupted while waiting for transaction %s: %w", hash, ctx.Err())
	case lastErr != nil:
		return fmt.Errorf("transaction %s: %w for %s and the last request failed (%v); the transaction may still have been applied, so look it up with its hash",
			hash, errRPCSilent, e.Timeout, lastErr)
	}
	return fmt.Errorf("transaction %s was %w after %s: it was not applied in time (on a busy network, a higher --inclusion-fee helps); it may still be applied, so look it up with its hash or raise --execute-timeout (it stays valid for %s)",
		hash, errNotFoundYet, e.Timeout, executeTimeBound)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// describeFailure turns a TransactionResult and its diagnostic events into one line: the result
// code, then the host's error and message when an "error" diagnostic event carries them.
func describeFailure(resultXDR string, diagnosticEvents []string) string {
	var result xdr.TransactionResult
	if err := xdr.SafeUnmarshalBase64(resultXDR, &result); err != nil {
		return "result could not be decoded"
	}
	code := strings.TrimPrefix(result.Result.Code.String(), "TransactionResultCode")
	if ops, ok := result.Result.GetResults(); ok && len(ops) == 1 {
		if ihf, ok := ops[0].Tr.GetInvokeHostFunctionResult(); ok {
			code = strings.TrimPrefix(ihf.Code.String(), "InvokeHostFunctionResultCodeInvokeHostFunction")
		}
	}
	if msg := hostError(diagnosticEvents); msg != "" {
		return code + ": " + msg
	}
	return code
}

// hostError returns the first "error" diagnostic event as "Type(Code) message args", or "".
func hostError(events []string) string {
	for _, raw := range events {
		var ev xdr.DiagnosticEvent
		if err := xdr.SafeUnmarshalBase64(raw, &ev); err != nil || ev.Event.Body.V0 == nil {
			continue
		}
		topics := ev.Event.Body.V0.Topics
		if len(topics) < 2 || topics[0].Type != xdr.ScValTypeScvSymbol || string(*topics[0].Sym) != "error" {
			continue
		}
		kind := strings.NewReplacer("ScErrorTypeSce", "", "ScErrorCodeScec", "").Replace(topics[1].String())
		parts := []string{kind}
		data := ev.Event.Body.V0.Data
		if vec, ok := data.GetVec(); ok && vec != nil {
			for _, v := range *vec {
				parts = append(parts, v.String())
			}
		} else if data.Type != xdr.ScValTypeScvVoid {
			parts = append(parts, data.String())
		}
		return strings.Join(parts, " ")
	}
	return ""
}

// authAddress names the address an auth entry needs a signature from.
func authAddress(entry xdr.SorobanAuthorizationEntry) string {
	cred := addressCredentials(&entry)
	if d := entry.Credentials.AddressWithDelegates; d != nil {
		cred = &d.AddressCredentials
	}
	if cred != nil {
		if s, err := cred.Address.String(); err == nil {
			return s
		}
	}
	return "another account"
}

// loadSecretKey reads the --execute key from the environment.
func loadSecretKey(getenv func(string) string) (*keypair.Full, error) {
	seed := strings.TrimSpace(getenv(secretKeyEnv))
	if seed == "" {
		return nil, fmt.Errorf("--execute needs the secret key of the fixture's source account in %s", secretKeyEnv)
	}
	kp, err := keypair.ParseFull(seed)
	if err != nil {
		// The parse error could echo part of the key.
		return nil, errors.New(secretKeyEnv + " is not a valid secret key (S...)")
	}
	return kp, nil
}

// FormatExecutions renders the execution results as a Markdown section under the report.
//
// The short hash links to a block explorer when one is known for the network (see explorerBase);
// explorer, when not empty, replaces the built-in choice. Read as plain text, the link is the
// short hash in brackets followed by its address. Every submitted call's full hash is also on stderr.
func FormatExecutions(network, explorer string, results []ExecResult) string {
	return formatExecutions(network, explorer, results, false, false)
}

// FormatExecutionsFull renders the execution table without folding passed calls away.
func FormatExecutionsFull(network, explorer string, results []ExecResult) string {
	return formatExecutions(network, explorer, results, true, false)
}

// FormatExecutionsMode renders the execution table. With ascii true it uses the plain status
// words, ASCII-only text and padded columns, with every call in one table (see FormatDiffsMode).
func FormatExecutionsMode(network, explorer string, results []ExecResult, ascii bool) string {
	return formatExecutions(network, explorer, results, ascii, ascii)
}

func executionCell(network, explorer string, r ExecResult, ascii bool) string {
	// Transaction hashes are hex from the RPC; the host's message and addresses are escaped.
	var cell string
	switch {
	case r.Ran:
		cell = fmt.Sprintf("%s: %s (tx %s)%s", statusRan.render(ascii), escapeCell(truncateFor(cmp.Or(r.Status, "SUCCESS"), 40, ascii)), txRef(network, explorer, r.TxHash), feeText(r))
	case r.Failed():
		cell = fmt.Sprintf("%s: %s (tx %s)%s", statusFailed.render(ascii), escapeCell(truncateFor(r.Failure, 300, ascii)), txRef(network, explorer, r.TxHash), feeText(r))
	default:
		cell = statusNotRun.render(ascii) + ": " + escapeCell(r.NotRun)
	}
	if ascii {
		cell = asciiEscape(cell)
	}
	return cell
}

func writeExecutionRows(b *strings.Builder, network, explorer string, results []ExecResult, ascii bool) {
	rows := make([][]string, 0, len(results))
	for _, r := range results {
		cpu, diff, memory := executedCells(r)
		if ascii {
			cpu, diff, memory = asciiEscape(cpu), asciiEscape(diff), asciiEscape(memory)
		}
		rows = append(rows, []string{tableCell(r.Name, ascii), executionCell(network, explorer, r, ascii), cpu, diff, memory})
	}
	renderTable(b, []string{"Function", "Execution", "Executed CPU", "vs Simulated CPU", "Memory (bytes)"}, rows,
		"|----------|-----------|--------------|------------------|----------------|\n", ascii)
}

// formatExecutions renders the execution results with a summary line, failed calls first, calls
// that did not run next, and passed calls folded into a <details> block unless full is set.
func formatExecutions(network, explorer string, results []ExecResult, full, ascii bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\nExecuted on %s after measuring, in the report order:\n\n", tableCell(network, ascii))

	var failed, notRun, ran []ExecResult
	for _, r := range results {
		switch {
		case r.Failed():
			failed = append(failed, r)
		case r.Ran:
			ran = append(ran, r)
		default:
			notRun = append(notRun, r)
		}
	}
	var parts []string
	if len(failed) > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", len(failed)))
	}
	if len(notRun) > 0 {
		parts = append(parts, fmt.Sprintf("%d not run", len(notRun)))
	}
	if len(ran) > 0 {
		parts = append(parts, fmt.Sprintf("%d ran", len(ran)))
	}
	if len(failed) == 0 && len(notRun) == 0 {
		parts = append([]string{"No failures"}, parts...)
	}
	calls := "calls"
	if len(results) == 1 {
		calls = "call"
	}
	fmt.Fprintf(&b, "**%s** (%d %s)\n\n", strings.Join(parts, summarySeparator.render(ascii)), len(results), calls)

	attention := append(append([]ExecResult{}, failed...), notRun...)
	if full {
		all := append(attention, ran...)
		writeExecutionRows(&b, network, explorer, all, ascii)
	} else {
		if len(attention) > 0 {
			writeExecutionRows(&b, network, explorer, attention, ascii)
		}
		if len(ran) > 0 {
			if len(attention) > 0 {
				b.WriteString("\n")
			}
			rows := "calls"
			if len(ran) == 1 {
				rows = "call"
			}
			fmt.Fprintf(&b, "<details>\n<summary>Ran (%d %s)</summary>\n\n", len(ran), rows)
			writeExecutionRows(&b, network, explorer, ran, ascii)
			b.WriteString("\n</details>\n")
		}
	}
	if len(failed) > 0 {
		b.WriteString("\nA call that simulates but fails when it runs usually has a footprint or resource estimate that is wrong for the ledger state it runs on.\n")
	}
	return b.String()
}

// truncateFor is truncate with a plain "..." suffix in ASCII mode instead of the ellipsis rune.
func truncateFor(s string, maxRunes int, ascii bool) string {
	if r := []rune(s); len(r) > maxRunes {
		if ascii {
			return string(r[:maxRunes]) + "..."
		}
		return string(r[:maxRunes]) + "…"
	}
	return s
}

// feeText states the fee the network charged next to the highest fee offered, in whole stroops.
func feeText(r ExecResult) string {
	if r.MaxFee == 0 {
		return ""
	}
	if !r.FeeKnown {
		return fmt.Sprintf(", fee offered up to %s", formatStroops(r.MaxFee))
	}
	return fmt.Sprintf(", fee charged %s of up to %s offered", formatStroops(r.FeeCharged), formatStroops(r.MaxFee))
}

// shortHash returns the first 12 characters of a hex transaction hash, or "?" if it is not hex.
func shortHash(h string) string {
	if len(h) > 12 {
		h = h[:12]
	}
	if h == "" || strings.Trim(h, "0123456789abcdefABCDEF") != "" {
		return "?"
	}
	return h
}

// explorerBase returns the address a transaction hash is appended to for network, or "" when core
// knows no explorer for it (a local network, say). Futurenet has no explorer page that works: Stellar
// Expert does not serve it, so its link is the public Horizon's record of the transaction, a JSON
// document whose "successful" and "result_xdr" fields tell how the call ended.
func explorerBase(network, override string) string {
	if override != "" {
		return strings.TrimRight(override, "/")
	}
	switch network {
	case "mainnet":
		return "https://stellar.expert/explorer/public/tx"
	case "testnet":
		return "https://stellar.expert/explorer/testnet/tx"
	case "futurenet":
		return "https://horizon-futurenet.stellar.org/transactions"
	}
	return ""
}

// parseExplorerURL checks the value of --explorer-url: an https address with a host, and nothing
// that could change where the link goes (user info, a query or a fragment).
func parseExplorerURL(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(s, " \t\r\n") {
		return "", fmt.Errorf("--explorer-url must be an https address such as https://explorer.example/tx (the hash is appended), without user info, query or fragment")
	}
	return strings.TrimRight(s, "/"), nil
}

// isFullHash reports whether h is a transaction hash: 64 hexadecimal characters. Only such a value
// is ever put in a link.
func isFullHash(h string) bool {
	if len(h) != 64 {
		return false
	}
	_, err := hex.DecodeString(h)
	return err == nil
}

// txRef renders a transaction hash for the table: the short hash in code style, linked to the
// explorer when there is one and the hash is a full hex hash.
func txRef(network, explorer, hash string) string {
	short := "`" + shortHash(hash) + "`"
	base := explorerBase(network, explorer)
	if base == "" || !isFullHash(hash) {
		return short
	}
	return "[" + short + "](" + base + "/" + strings.ToLower(hash) + ")"
}

func truncate(s string, maxRunes int) string {
	if r := []rune(s); len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return s
}
