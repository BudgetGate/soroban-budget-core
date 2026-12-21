package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

// chooseProvider fetches the network caps from the first RPC URL in urls that answers. urlList
// holds the main URL followed by any fallback URLs. It returns the chosen URL, its caps, and
// the URLs still untried, in order. Later candidates are only tried when an earlier one cannot
// be reached (or cannot serve the caps), and every candidate after the first chosen one is
// checked against the chosen network passphrase before use in switchProvider.
func chooseProvider(ctx context.Context, urls []string, stderr io.Writer) (string, NetworkCaps, []string, error) {
	var attempts []string
	for i, u := range urls {
		if ctx.Err() != nil {
			return "", NetworkCaps{}, nil, ctx.Err()
		}
		caps, err := FetchNetworkCaps(ctx, u)
		if err != nil {
			attempts = append(attempts, fmt.Sprintf("%s: %v", redactURL(u), err))
			continue
		}
		if i > 0 {
			fmt.Fprintf(stderr, "Using fallback RPC %s for this run (%s, protocol %d).\n", redactURL(u), networkName(caps.Passphrase), caps.ProtocolVersion)
		}
		return u, caps, append([]string(nil), urls[i+1:]...), nil
	}
	return "", NetworkCaps{}, nil, fmt.Errorf("no RPC answered: %s", strings.Join(attempts, "; "))
}

// switchProvider finds the next fallback RPC that answers and reports the same network
// passphrase as the run (wantPass). A fallback on another network is skipped with a message,
// so a run never mixes networks. On success it returns the URL and the fallbacks still untried.
func switchProvider(ctx context.Context, fallbacks []string, wantPass string, stderr io.Writer) (string, []string, bool) {
	for i, u := range fallbacks {
		if ctx.Err() != nil {
			return "", nil, false
		}
		body, err := postJSONRPC(ctx, u, "getNetwork", nil)
		if err != nil {
			fmt.Fprintf(stderr, "Fallback RPC %s cannot be reached: %v\n", redactURL(u), err)
			continue
		}
		_, pass, err := parseNetworkInfo(body)
		if err != nil {
			fmt.Fprintf(stderr, "Fallback RPC %s is not usable: %v\n", redactURL(u), err)
			continue
		}
		if pass != wantPass {
			fmt.Fprintf(stderr, "Fallback RPC %s serves %s, not %s; not using it.\n", redactURL(u), networkName(pass), networkName(wantPass))
			continue
		}
		fmt.Fprintf(stderr, "Using fallback RPC %s for this run (%s).\n", redactURL(u), networkName(pass))
		return u, append([]string(nil), fallbacks[i+1:]...), true
	}
	if len(fallbacks) > 0 {
		fmt.Fprintln(stderr, "No fallback RPC is on the same network; the run stops.")
	}
	return "", nil, false
}

// hasUnusableFailure reports whether any failed call failed because the RPC itself gave no
// usable answer (unreachable, HTTP error, broken response), as opposed to a simulation error
// from the contract, which is a result and never triggers a fallback.
func hasUnusableFailure(failures []callFailure) bool {
	for _, f := range failures {
		var unusable *unusableRPCError
		if errors.As(f.Err, &unusable) {
			return true
		}
	}
	return false
}
