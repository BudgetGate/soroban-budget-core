package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// authKeysEnv holds the secret keys of other accounts that approve calls run with --execute,
// separated by commas or whitespace. Like secretKeyEnv it is never a flag.
const authKeysEnv = "BUDGET_GATE_AUTH_KEYS"

// authValidLedgers is how many ledgers a signed authorization stays valid. At testnet's 5 seconds a
// ledger it outlasts executeTimeBound twice over, so the transaction always expires first.
const authValidLedgers = 120

// loadAuthKeys reads the extra signing keys, by address. An error names a key by its position only.
func loadAuthKeys(getenv func(string) string) (map[string]*keypair.Full, error) {
	fields := strings.FieldsFunc(getenv(authKeysEnv), func(r rune) bool {
		return strings.ContainsRune(", \t\r\n", r)
	})
	keys := map[string]*keypair.Full{}
	for i, seed := range fields {
		kp, err := keypair.ParseFull(seed)
		if err != nil {
			// The parse error could echo part of the key.
			return nil, fmt.Errorf("key %d in %s is not a valid secret key (S...)", i+1, authKeysEnv)
		}
		keys[kp.Address()] = kp
	}
	return keys, nil
}

// addressCredentials returns the entry's address credentials, or nil when it has none that one
// account key can sign (source-account credentials, or credentials with delegates).
func addressCredentials(entry *xdr.SorobanAuthorizationEntry) *xdr.SorobanAddressCredentials {
	switch entry.Credentials.Type {
	case xdr.SorobanCredentialsTypeSorobanCredentialsAddress:
		return entry.Credentials.Address
	case xdr.SorobanCredentialsTypeSorobanCredentialsAddressV2:
		return entry.Credentials.AddressV2
	}
	return nil
}

// authKey returns the key that can sign the entry, or nil.
func (e Executor) authKey(entry *xdr.SorobanAuthorizationEntry) *keypair.Full {
	if addressCredentials(entry) == nil {
		return nil
	}
	addr := authAddress(*entry)
	if addr == e.Key.Address() {
		return e.Key
	}
	return e.AuthKeys[addr]
}

// signAuth signs every entry that the transaction's own signature does not cover. It returns how
// many it signed and the addresses it has no key for; with any missing, the entries are unusable.
func (e Executor) signAuth(entries []xdr.SorobanAuthorizationEntry, latestLedger int64) (signed int, missing []string, err error) {
	for i := range entries {
		entry := &entries[i]
		if entry.Credentials.Type == xdr.SorobanCredentialsTypeSorobanCredentialsSourceAccount {
			continue
		}
		key := e.authKey(entry)
		if key == nil {
			if addr := authAddress(*entry); !slices.Contains(missing, addr) {
				missing = append(missing, addr)
			}
			continue
		}
		if err := signAuthEntry(entry, key, e.Passphrase, xdr.Uint32(latestLedger+authValidLedgers)); err != nil {
			return 0, nil, err
		}
		signed++
	}
	return signed, missing, nil
}

// signAuthEntry fills in the expiry ledger and signature of an entry with address credentials. The
// nonce is the one the simulation chose, since the simulated footprint names it.
func signAuthEntry(entry *xdr.SorobanAuthorizationEntry, key *keypair.Full, passphrase string, expires xdr.Uint32) error {
	cred := addressCredentials(entry)
	if cred == nil {
		return errors.New("the authorization entry has no address credentials to sign")
	}
	cred.SignatureExpirationLedger = expires

	hash, err := authHash(entry, passphrase)
	if err != nil {
		return err
	}
	sig, err := key.Sign(hash[:])
	if err != nil {
		return fmt.Errorf("failed to sign an authorization entry: %w", err)
	}
	publicKey, err := strkey.Decode(strkey.VersionByteAccountID, key.Address())
	if err != nil {
		return fmt.Errorf("failed to decode a signer's address: %w", err)
	}
	cred.Signature = accountSignature(publicKey, sig)
	return nil
}

// authHash returns the hash an address signs to approve the entry. V2 credentials also bind the address.
func authHash(entry *xdr.SorobanAuthorizationEntry, passphrase string) ([32]byte, error) {
	cred := addressCredentials(entry)
	networkID := xdr.Hash(network.ID(passphrase))
	preimage := xdr.HashIdPreimage{
		Type: xdr.EnvelopeTypeEnvelopeTypeSorobanAuthorization,
		SorobanAuthorization: &xdr.HashIdPreimageSorobanAuthorization{
			NetworkId: networkID, Nonce: cred.Nonce, SignatureExpirationLedger: cred.SignatureExpirationLedger, Invocation: entry.RootInvocation,
		},
	}
	if entry.Credentials.Type == xdr.SorobanCredentialsTypeSorobanCredentialsAddressV2 {
		preimage = xdr.HashIdPreimage{
			Type: xdr.EnvelopeTypeEnvelopeTypeSorobanAuthorizationWithAddress,
			SorobanAuthorizationWithAddress: &xdr.HashIdPreimageSorobanAuthorizationWithAddress{
				NetworkId: networkID, Nonce: cred.Nonce, SignatureExpirationLedger: cred.SignatureExpirationLedger, Address: cred.Address, Invocation: entry.RootInvocation,
			},
		}
	}
	raw, err := preimage.MarshalBinary()
	if err != nil {
		return [32]byte{}, fmt.Errorf("failed to encode an authorization entry: %w", err)
	}
	return sha256.Sum256(raw), nil
}

// accountSignature is the value a Stellar account's authorization expects: a vector with one
// {public_key, signature} map, its keys in order.
func accountSignature(publicKey, signature []byte) xdr.ScVal {
	field := func(name string, value []byte) xdr.ScMapEntry {
		sym, b := xdr.ScSymbol(name), xdr.ScBytes(value)
		return xdr.ScMapEntry{Key: xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym}, Val: xdr.ScVal{Type: xdr.ScValTypeScvBytes, Bytes: &b}}
	}
	m := &xdr.ScMap{field("public_key", publicKey), field("signature", signature)}
	vec := &xdr.ScVec{{Type: xdr.ScValTypeScvMap, Map: &m}}
	return xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: &vec}
}
