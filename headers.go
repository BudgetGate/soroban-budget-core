package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// rpcHeadersEnv holds custom HTTP headers for RPC requests. It is environment-only (no flag that
// takes a secret value) so keys stay out of process listings and shell history. The format is
// "Name: value" pairs separated by semicolons or newlines, for example:
//
//	Authorization: Bearer token; X-API-Key: abc
const rpcHeadersEnv = "SOROBAN_RPC_HEADERS"

// parseRPCHeaders reads the header list from the environment value. Errors name the pair index
// only and never echo the value, so a secret in a malformed value cannot leak to logs.
func parseRPCHeaders(raw string) (http.Header, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	headers := http.Header{}
	pairs := splitHeaderPairs(raw)
	count := 0
	for _, pair := range pairs {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		count++
		name, value, ok := strings.Cut(pair, ":")
		if !ok {
			return nil, fmt.Errorf("%s is malformed: expected \"Name: value\" pairs separated by semicolons or newlines; pair %d has no colon", rpcHeadersEnv, count)
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if !validHeaderName(name) {
			return nil, fmt.Errorf("%s is malformed: pair %d has an invalid header name", rpcHeadersEnv, count)
		}
		if !validHeaderValue(value) {
			return nil, fmt.Errorf("%s is malformed: pair %d has an invalid header value", rpcHeadersEnv, count)
		}
		headers.Set(name, value)
	}
	if len(headers) == 0 {
		return nil, fmt.Errorf("%s is malformed: no headers found", rpcHeadersEnv)
	}
	return headers, nil
}

// splitHeaderPairs splits on semicolons and line breaks.
func splitHeaderPairs(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool {
		return r == ';' || r == '\n'
	})
}

// validHeaderName reports whether name is an HTTP token (letters, digits and a few symbols).
func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("!#$%&'*+-.^_`|~", r):
		default:
			return false
		}
	}
	return true
}

// validHeaderValue rejects control characters (including CR and LF, which would allow header
// injection) and the NUL byte.
func validHeaderValue(value string) bool {
	for _, r := range value {
		if r == '\x7f' || (r < 0x20 && r != '\t') {
			return false
		}
	}
	return true
}

type rpcHeadersContextKey struct{}

// withRPCHeaders attaches the custom headers to ctx so every RPC request made with ctx sends them.
func withRPCHeaders(ctx context.Context, headers http.Header) context.Context {
	if len(headers) == 0 {
		return ctx
	}
	return context.WithValue(ctx, rpcHeadersContextKey{}, headers)
}

// rpcHeadersFrom returns the custom headers attached to ctx, or nil.
func rpcHeadersFrom(ctx context.Context) http.Header {
	h, _ := ctx.Value(rpcHeadersContextKey{}).(http.Header)
	return h
}
