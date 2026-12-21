package main

import (
	"bytes"
	"context"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func settings(kv ...string) []debug.BuildSetting {
	var out []debug.BuildSetting
	for i := 0; i+1 < len(kv); i += 2 {
		out = append(out, debug.BuildSetting{Key: kv[i], Value: kv[i+1]})
	}
	return out
}

func TestResolveBuild(t *testing.T) {
	const rev = "35b95e7a5b2c9d8e7f6a5b4c3d2e1f0a9b8c7d6e"
	tests := []struct {
		name     string
		linked   string
		info     *debug.BuildInfo
		ok       bool
		want     string
		wantMod  bool
		wantComm string
	}{
		{name: "release binary reports its tag exactly", linked: "v0.2.8",
			info: &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}, Settings: settings("vcs.revision", rev, "vcs.modified", "false")},
			ok:   true, want: "v0.2.8", wantComm: rev},
		{name: "release workflow build that is not a tag", linked: "dev",
			info: &debug.BuildInfo{Settings: settings("vcs.revision", rev)}, ok: true, want: "dev", wantComm: rev},
		{name: "go install at a version", info: &debug.BuildInfo{Main: debug.Module{Path: "github.com/budgetgate/soroban-budget-core", Version: "v0.2.7"}},
			ok: true, want: "v0.2.7"},
		{name: "go install of a pseudo-version", info: &debug.BuildInfo{Main: debug.Module{Version: "v0.2.9-0.20261217101500-35b95e7a5b2c"}},
			ok: true, want: "v0.2.9-0.20261217101500-35b95e7a5b2c"},
		{name: "checkout, clean", info: &debug.BuildInfo{Main: debug.Module{Version: "v0.2.8-0.20261216-35b95e7a5b2c"}, Settings: settings("vcs", "git", "vcs.revision", rev, "vcs.modified", "false")},
			ok: true, want: "dev+35b95e7", wantComm: rev},
		{name: "checkout, local changes", info: &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}, Settings: settings("vcs.revision", rev, "vcs.modified", "true")},
			ok: true, want: "dev+35b95e7-dirty", wantMod: true, wantComm: rev},
		{name: "go run", info: &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, ok: true, want: "dev"},
		{name: "build without Git or from a source archive", info: &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}, Settings: settings("-trimpath", "true")},
			ok: true, want: "dev"},
		{name: "empty module version", info: &debug.BuildInfo{}, ok: true, want: "dev"},
		{name: "no build information", ok: false, want: "dev"},
		{name: "ok without info", ok: true, want: "dev"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveBuild(tt.linked, tt.info, tt.ok)
			assert.Equal(t, tt.want, got.Version)
			assert.Equal(t, tt.wantMod, got.Modified)
			assert.Equal(t, tt.wantComm, got.Commit)
		})
	}
}

func TestVersionLines(t *testing.T) {
	const rev = "35b95e7a5b2c9d8e7f6a5b4c3d2e1f0a9b8c7d6e"
	assert.Equal(t, "budget-core v0.2.8\ngo: go1.26.12\nplatform: linux/amd64\ncommit: "+rev+"\n",
		versionLines(buildInfo{Version: "v0.2.8", Commit: rev}, "go1.26.12", "linux", "amd64"))
	assert.Equal(t, "budget-core dev+35b95e7-dirty\ngo: go1.26.12\nplatform: windows/arm64\ncommit: "+rev+" (modified)\n",
		versionLines(buildInfo{Version: "dev+35b95e7-dirty", Commit: rev, Modified: true}, "go1.26.12", "windows", "arm64"))
	assert.Contains(t, versionLines(buildInfo{Version: "v0.2.7"}, "go1.26.12", "darwin", "arm64"), "commit: unknown\n")
}

func TestVersionVerboseFlag(t *testing.T) {
	old := version
	version = "v0.2.8"
	t.Cleanup(func() { version = old })

	var stdout, stderr bytes.Buffer
	assert.Equal(t, exitOK, run(context.Background(), []string{"--version", "--verbose"}, strings.NewReader(""), &stdout, &stderr))
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	assert.Equal(t, "budget-core v0.2.8", lines[0])
	assert.Len(t, lines, 4)
	assert.Empty(t, stderr.String())

	stdout.Reset()
	assert.Equal(t, exitOK, run(context.Background(), []string{"--version"}, strings.NewReader(""), &stdout, &stderr))
	assert.Equal(t, "budget-core v0.2.8\n", stdout.String(), "--version alone stays one line")

	stdout.Reset()
	stderr.Reset()
	// Without --version, --verbose is a run with more detail, which needs --new or --fixture.
	assert.Equal(t, exitError, run(context.Background(), []string{"--verbose"}, strings.NewReader(""), &stdout, &stderr))
	assert.Contains(t, stderr.String(), "Must provide either --new or --fixture.")
	assert.Empty(t, stdout.String())
}

// The binary the tests run is built from a checkout or a CI workspace; whatever it is, the
// function returns something sensible and never an empty string.
func TestCurrentVersionIsNeverEmpty(t *testing.T) {
	assert.NotEmpty(t, currentVersion())
	assert.NotEmpty(t, verboseVersion())
}
