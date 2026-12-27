package main

import (
	"strings"
	"testing"
)

func TestSetupRequiresFixture(t *testing.T) {
	code, _, errOut := runCLI(t, "--setup", "testdata/fixture.json")
	if code != exitError {
		t.Fatalf("exit code = %d, want %d", code, exitError)
	}
	if !strings.Contains(errOut, "--setup requires --fixture") {
		t.Fatalf("stderr = %q, want requires --fixture message", errOut)
	}
}

func TestSetupRequiresSecretKey(t *testing.T) {
	t.Setenv(secretKeyEnv, "")
	code, _, errOut := runCLI(t, "--fixture", "testdata/fixture.json", "--setup", "testdata/fixture.json")
	if code != exitError {
		t.Fatalf("exit code = %d, want %d", code, exitError)
	}
	if !strings.Contains(errOut, "--setup needs the secret key") || !strings.Contains(errOut, secretKeyEnv) {
		t.Fatalf("stderr = %q, want setup secret key error naming %s", errOut, secretKeyEnv)
	}
}

func TestSetupRefusesPublicNetwork(t *testing.T) {
	// runSetupFixture checks the network before any RPC call or key use.
	var out, errOut strings.Builder
	caps := NetworkCaps{Passphrase: "Public Global Stellar Network ; September 2015"}
	code := runSetupFixture(t.Context(), caps, []FixtureEntry{{Name: "seed"}}, &Executor{}, "http://127.0.0.1:1", &errOut, &out)
	if code != exitError || !strings.Contains(errOut.String(), "public network") {
		t.Fatalf("runSetupFixture on public network = %d, %q; want exitError naming public network", code, errOut.String())
	}
}
