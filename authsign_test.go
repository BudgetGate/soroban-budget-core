package main

import (
	"context"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// authEntry returns an unsigned entry of the given credentials type for kp, as a simulation records it.
func authEntry(t *testing.T, kp *keypair.Full, kind xdr.SorobanCredentialsType) xdr.SorobanAuthorizationEntry {
	t.Helper()
	id, err := xdr.AddressToAccountId(kp.Address())
	require.NoError(t, err)
	cred := xdr.SorobanAddressCredentials{
		Address: xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &id},
		Nonce:   42, Signature: xdr.ScVal{Type: xdr.ScValTypeScvVoid},
	}
	entry := xdr.SorobanAuthorizationEntry{
		Credentials: xdr.SorobanCredentials{Type: kind},
		RootInvocation: xdr.SorobanAuthorizedInvocation{Function: xdr.SorobanAuthorizedFunction{
			Type: xdr.SorobanAuthorizedFunctionTypeSorobanAuthorizedFunctionTypeContractFn,
			ContractFn: &xdr.InvokeContractArgs{
				ContractAddress: xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &xdr.ContractId{1}},
				FunctionName:    "transfer",
			},
		}},
	}
	switch kind {
	case xdr.SorobanCredentialsTypeSorobanCredentialsAddress:
		entry.Credentials.Address = &cred
	case xdr.SorobanCredentialsTypeSorobanCredentialsAddressV2:
		entry.Credentials.AddressV2 = &cred
	case xdr.SorobanCredentialsTypeSorobanCredentialsAddressWithDelegates:
		entry.Credentials.AddressWithDelegates = &xdr.SorobanAddressCredentialsWithDelegates{AddressCredentials: cred}
	}
	return entry
}

func TestExecute_SignsForOtherAccounts(t *testing.T) {
	source, bob, carol := keypair.MustRandom(), keypair.MustRandom(), keypair.MustRandom()
	const (
		v1        = xdr.SorobanCredentialsTypeSorobanCredentialsAddress
		v2        = xdr.SorobanCredentialsTypeSorobanCredentialsAddressV2
		delegates = xdr.SorobanCredentialsTypeSorobanCredentialsAddressWithDelegates
	)
	tests := []struct {
		name    string
		entries []xdr.SorobanAuthorizationEntry
		keys    []*keypair.Full
		signers []*keypair.Full
		notRun  string
	}{
		{"one other account", []xdr.SorobanAuthorizationEntry{authEntry(t, source, xdr.SorobanCredentialsTypeSorobanCredentialsSourceAccount), authEntry(t, bob, v1)}, []*keypair.Full{bob}, []*keypair.Full{nil, bob}, ""},
		{"v2 credentials", []xdr.SorobanAuthorizationEntry{authEntry(t, bob, v2)}, []*keypair.Full{bob}, []*keypair.Full{bob}, ""},
		{"two accounts, in any key order", []xdr.SorobanAuthorizationEntry{authEntry(t, bob, v1), authEntry(t, carol, v1)}, []*keypair.Full{carol, bob}, []*keypair.Full{bob, carol}, ""},
		{"the source's own address entry", []xdr.SorobanAuthorizationEntry{authEntry(t, source, v1)}, nil, []*keypair.Full{source}, ""},
		{"one key missing", []xdr.SorobanAuthorizationEntry{authEntry(t, bob, v1), authEntry(t, carol, v1), authEntry(t, carol, v1)}, []*keypair.Full{bob}, nil, "needs a signature from " + carol.Address()},
		{"both keys missing", []xdr.SorobanAuthorizationEntry{authEntry(t, bob, v1), authEntry(t, carol, v1)}, nil, nil, "needs a signature from " + bob.Address() + ", " + carol.Address()},
		{"delegates are not supported", []xdr.SorobanAuthorizationEntry{authEntry(t, bob, delegates)}, []*keypair.Full{bob}, nil, "needs a signature from " + bob.Address()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &execRPC{t: t, sim: simWithAuth(t, tt.entries...), sends: []string{"sendtransaction_pending.json"}, gets: []string{"gettransaction_success.json"}}
			ts := f.serve()
			defer ts.Close()
			e := testExecutor(ts.URL, source)
			e.AuthKeys = map[string]*keypair.Full{}
			for _, k := range tt.keys {
				e.AuthKeys[k.Address()] = k
			}
			res, err := e.Execute(context.Background(), FixtureEntry{Name: "transfer", XDR: transferEnvelope(t, source)})
			require.NoError(t, err)
			if tt.notRun != "" {
				assert.Equal(t, tt.notRun, res.NotRun)
				assert.Empty(t, f.sent)
				return
			}
			assert.True(t, res.Ran)
			require.Len(t, f.simDraft, 2, "simulated again with the signed entries")
			require.Len(t, f.sent, 1)

			var env xdr.TransactionEnvelope
			require.NoError(t, xdr.SafeUnmarshalBase64(f.sent[0], &env))
			auth := env.V1.Tx.Operations[0].Body.InvokeHostFunctionOp.Auth
			require.Len(t, auth, len(tt.signers))
			for i, signer := range tt.signers {
				if signer == nil {
					assert.Equal(t, xdr.SorobanCredentialsTypeSorobanCredentialsSourceAccount, auth[i].Credentials.Type)
					continue
				}
				cred := addressCredentials(&auth[i])
				require.NotNil(t, cred)
				assert.Equal(t, xdr.Int64(42), cred.Nonce, "the simulation's nonce is kept")
				assert.Greater(t, int64(cred.SignatureExpirationLedger), int64(authValidLedgers))
				hash, err := authHash(&auth[i], network.TestNetworkPassphrase)
				require.NoError(t, err)
				sigs, ok := cred.Signature.GetVec()
				require.True(t, ok)
				fields, ok := (*sigs)[0].GetMap()
				require.True(t, ok)
				require.Len(t, *fields, 2)
				assert.Equal(t, xdr.ScSymbol("public_key"), *(*fields)[0].Key.Sym)
				assert.NoError(t, signer.Verify(hash[:], *(*fields)[1].Val.Bytes))
			}
		})
	}
}

func TestLoadAuthKeys(t *testing.T) {
	a, b := keypair.MustRandom(), keypair.MustRandom()
	get := func(v string) func(string) string {
		return func(name string) string {
			assert.Equal(t, authKeysEnv, name)
			return v
		}
	}
	for _, v := range []string{a.Seed() + "," + b.Seed(), " " + a.Seed() + " \n" + b.Seed() + ",\n"} {
		keys, err := loadAuthKeys(get(v))
		require.NoError(t, err)
		assert.Len(t, keys, 2)
		assert.Contains(t, keys, a.Address())
		assert.Contains(t, keys, b.Address())
	}
	keys, err := loadAuthKeys(get(""))
	require.NoError(t, err)
	assert.Empty(t, keys)

	broken := b.Seed()[:50]
	_, err = loadAuthKeys(get(a.Seed() + "," + broken))
	require.ErrorContains(t, err, "key 2 in BUDGET_GATE_AUTH_KEYS is not a valid secret key")
	assert.NotContains(t, err.Error(), broken[:8], "never echoes part of a key")
}

func TestRunExecute_AuthKeysNeverPrinted(t *testing.T) {
	dir := t.TempDir()
	source, bob := keypair.MustRandom(), keypair.MustRandom()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "transfer", "fixture_id": "t", "xdr": "`+transferEnvelope(t, source)+`"}]`)
	t.Setenv(secretKeyEnv, source.Seed())
	for _, tt := range []struct {
		name, keys string
		code       int
	}{{"valid", bob.Seed(), exitOK}, {"broken", bob.Seed()[:50], exitError}} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(authKeysEnv, tt.keys)
			f := &execRPC{t: t, sim: simWithAuth(t, authEntry(t, bob, xdr.SorobanCredentialsTypeSorobanCredentialsAddress)),
				sends: []string{"sendtransaction_pending.json"}, gets: []string{"gettransaction_success.json"}}
			ts := f.serve()
			defer ts.Close()
			var stdout, stderr strings.Builder
			code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--execute"}, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tt.code, code, stderr.String())
			assert.NotContains(t, stdout.String()+stderr.String(), bob.Seed()[:8])
			if code == exitOK {
				// 218,663 simulated by the fake; 203,183 in the captured transaction.
				assert.Contains(t, stdout.String(), "| 203183 | -15480 (-7.08%) | 51585 |")
			}
		})
	}
}
