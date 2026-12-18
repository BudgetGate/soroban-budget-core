package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// versionTimeout bounds the getVersionInfo request on its own, so a slow or hung server cannot
// delay or fail a run for the sake of a footer line.
const versionTimeout = 5 * time.Second

// maxVersionRunes bounds the version text taken from a server.
const maxVersionRunes = 64

// RPCVersion is what an RPC server reports about its software with getVersionInfo.
type RPCVersion struct {
	Version         string // sanitized and shortened; see cleanVersion
	ProtocolVersion int    // highest protocol the software supports; 0 when not reported
}

// FetchRPCVersion asks the server for its version. It is best effort: a server without the
// method, an unusable answer or a timeout all return ok=false, and the caller leaves the
// version out.
func FetchRPCVersion(ctx context.Context, cfg rpcConfig, rpcURL string) (RPCVersion, bool) {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	body, err := postJSONRPC(ctx, cfg, rpcURL, "getVersionInfo", nil)
	if err != nil {
		return RPCVersion{}, false
	}
	return parseVersionInfo(body)
}

// parseVersionInfo reads a getVersionInfo response. Current stellar-rpc names the fields
// version and protocolVersion (captured in testdata/getversioninfo_*.json); older releases used
// protocol_version.
func parseVersionInfo(body []byte) (RPCVersion, bool) {
	var resp struct {
		Result struct {
			Version         string `json:"version"`
			ProtocolVersion int    `json:"protocolVersion"`
			OldProtocol     int    `json:"protocol_version"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return RPCVersion{}, false
	}
	v := cleanVersion(resp.Result.Version)
	if v == "" {
		return RPCVersion{}, false
	}
	protocol := resp.Result.ProtocolVersion
	if protocol == 0 {
		protocol = resp.Result.OldProtocol
	}
	return RPCVersion{Version: v, ProtocolVersion: max(protocol, 0)}, true
}

// cleanVersion makes text from a server safe to print on a terminal and in a PR comment: only
// letters, digits and ". _ + - ~" survive, and at most maxVersionRunes of them.
func cleanVersion(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == maxVersionRunes {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune("._+-~", r):
			b.WriteRune(r)
			n++
		}
	}
	return b.String()
}

// Line is the footer text naming the server version, or "" when it is not known.
func (v RPCVersion) Line() string {
	if v.Version == "" {
		return ""
	}
	return "RPC server version " + v.Version + "."
}

// ProtocolNote warns when the server software and the network's protocol (the one the limits
// were read at) differ, or returns "". Both are reported by the same server, so a difference
// means the numbers may come from software that does not match the network.
func (v RPCVersion) ProtocolNote(networkProtocol int) string {
	if v.ProtocolVersion <= 0 || networkProtocol <= 0 || v.ProtocolVersion == networkProtocol {
		return ""
	}
	return fmt.Sprintf("The RPC server software is built for protocol %d, but the network limits above are from protocol %d.", v.ProtocolVersion, networkProtocol)
}
