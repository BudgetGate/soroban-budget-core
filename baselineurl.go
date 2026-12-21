package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// readBaseline reads the baseline from a file, standard input ("-") or an https URL. A URL is
// downloaded with the run's HTTP client (--rpc-timeout) and must answer 200 within maxInputBytes;
// anything else exits 2 and never falls back to an empty baseline. Plain http is refused, since
// the snapshot decides what counts as a regression. Messages name only the scheme and host:
// such URLs often carry a token.
func readBaseline(ctx context.Context, path string, stdin io.Reader, stderr io.Writer) (*Snapshot, int) {
	switch {
	case hasScheme(path, "http"):
		fmt.Fprintf(stderr, "Error: --baseline %s uses plain http; only https URLs are read, so the baseline cannot be changed on the way.\n", redactURL(path))
		return nil, exitError
	case hasScheme(path, "https"):
		s, err := downloadSnapshot(ctx, path)
		if err != nil {
			fmt.Fprintf(stderr, "Error downloading baseline from %s: %v\n", redactURL(path), err)
			return nil, exitError
		}
		return s, exitOK
	}
	return readSnapshot("baseline", path, stdin, stderr)
}

// hasScheme reports whether path starts with scheme:// in any case.
func hasScheme(path, scheme string) bool {
	return len(path) > len(scheme)+3 && strings.EqualFold(path[:len(scheme)+3], scheme+"://")
}

// downloadSnapshot fetches and parses a snapshot from an https URL. Errors never contain the URL's
// path, query or userinfo.
func downloadSnapshot(ctx context.Context, rawURL string) (*Snapshot, error) {
	client := *rpcConfigFrom(ctx).httpClient()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return errors.New("redirected to a URL that is not https")
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errors.New("not a valid URL")
	}
	req.Header.Set("User-Agent", userAgent(ctx))
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, hideURL(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxInputBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading the response: %w", hideURL(err))
	}
	if len(body) > maxInputBytes {
		return nil, fmt.Errorf("the response is larger than %d MiB", maxInputBytes>>20)
	}
	s, err := ParseSnapshot(strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	return s, nil
}
