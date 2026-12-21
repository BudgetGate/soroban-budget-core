package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gitRepo makes a repository in a new folder with one committed file and returns the folder and
// the commit.
func gitRepo(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, out)
		return strings.TrimSpace(string(out))
	}
	git("init", "--quiet")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lib.rs"), []byte("v1\n"), 0o644))
	git("add", "lib.rs")
	git("commit", "--quiet", "-m", "v1")
	return dir, git("rev-parse", "HEAD")
}

func TestGitCommit(t *testing.T) {
	sha := regexp.MustCompile(`^[0-9a-f]{40}$`)
	tests := []struct {
		name    string
		change  func(t *testing.T, dir string)
		dirty   bool
		wantErr string
	}{
		{name: "clean", change: func(*testing.T, string) {}},
		{name: "a tracked file changed", dirty: true, change: func(t *testing.T, dir string) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, "lib.rs"), []byte("v2\n"), 0o644))
		}},
		{name: "a change staged", dirty: true, change: func(t *testing.T, dir string) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, "lib.rs"), []byte("v2\n"), 0o644))
			require.NoError(t, exec.Command("git", "-C", dir, "add", "lib.rs").Run())
		}},
		{name: "only an untracked file", change: func(t *testing.T, dir string) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, "snapshot.json"), []byte("{}"), 0o644))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, head := gitRepo(t)
			tt.change(t, dir)
			got, err := gitCommit(context.Background(), dir)
			require.NoError(t, err)
			want := head
			if tt.dirty {
				want += dirtySuffix
			}
			assert.Equal(t, want, got)
			assert.Regexp(t, sha, strings.TrimSuffix(got, dirtySuffix))
		})
	}

	t.Run("not a repository", func(t *testing.T) {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("git is not installed")
		}
		// A folder of its own, so no repository above it is found. GIT_CEILING_DIRECTORIES stops
		// git from looking further up than the temporary folder.
		dir := t.TempDir()
		t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
		_, err := gitCommit(context.Background(), dir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "needs a Git working tree")
	})
	t.Run("no commit yet", func(t *testing.T) {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("git is not installed")
		}
		dir := t.TempDir()
		require.NoError(t, exec.Command("git", "-C", dir, "init", "--quiet").Run())
		_, err := gitCommit(context.Background(), dir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no commit yet")
	})
	t.Run("git not installed", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		_, err := gitCommit(context.Background(), ".")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "needs Git, which was not found on PATH")
	})
}

// A fixture run with --commit-sha auto records the commit of the folder it runs in.
func TestRunCommitSHAAuto(t *testing.T) {
	// The test changes folder, and paddingRPC reads its captured responses from testdata/ on each
	// request, so those two are read now and served here; simulations go on to paddingRPC.
	inner := paddingRPC(t, 91406, 50000)
	defer inner.Close()
	ledgerEntries, network := capturedFile(t, "getledgerentries_config.json"), capturedFile(t, "getnetwork.json")
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		switch {
		case bytes.Contains(body, []byte(`"getLedgerEntries"`)):
			_, _ = w.Write(ledgerEntries)
		case bytes.Contains(body, []byte(`"getNetwork"`)):
			_, _ = w.Write(network)
		default:
			resp, err := http.Post(inner.URL, "application/json", bytes.NewReader(body))
			require.NoError(t, err)
			defer resp.Body.Close()
			_, _ = io.Copy(w, resp.Body)
		}
	}))
	defer rpc.Close()
	xdr := validFixtureXDR(t)
	measure := func(t *testing.T, dir string, commit string) (int, Snapshot, string, string) {
		t.Helper()
		t.Chdir(dir)
		require.NoError(t, os.WriteFile("fixture.json", []byte(`[{"name": "f", "fixture_id": "t", "xdr": "`+xdr+`"}]`), 0o644))
		out := filepath.Join(t.TempDir(), "snapshot.json")
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--fixture", "fixture.json", "--commit-sha", commit, "--output-json", out, "--rpc-url", rpc.URL}, strings.NewReader(""), &stdout, &stderr)
		var snap Snapshot
		if b, err := os.ReadFile(out); err == nil {
			require.NoError(t, json.Unmarshal(b, &snap))
		}
		return code, snap, stdout.String(), stderr.String()
	}

	t.Run("clean", func(t *testing.T) {
		dir, head := gitRepo(t)
		// fixture.json is untracked, which does not make the commit dirty.
		code, snap, stdout, stderr := measure(t, dir, "auto")
		require.Equal(t, exitOK, code, stderr)
		assert.Equal(t, head, snap.CommitSHA)
		assert.Contains(t, stdout, "**New snapshot:** commit "+head[:7]+",")
	})
	t.Run("dirty", func(t *testing.T) {
		dir, head := gitRepo(t)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "lib.rs"), []byte("v2\n"), 0o644))
		code, snap, stdout, stderr := measure(t, dir, "auto")
		require.Equal(t, exitOK, code, stderr)
		assert.Equal(t, head+"-dirty", snap.CommitSHA)
		assert.Contains(t, stdout, "**New snapshot:** commit "+head[:7]+"-dirty,", "the report keeps the suffix")
	})
	t.Run("an explicit commit is kept as given", func(t *testing.T) {
		dir, _ := gitRepo(t)
		code, snap, _, stderr := measure(t, dir, "abc1234")
		require.Equal(t, exitOK, code, stderr)
		assert.Equal(t, "abc1234", snap.CommitSHA)
	})
	t.Run("outside a repository", func(t *testing.T) {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("git is not installed")
		}
		dir := t.TempDir()
		t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
		code, _, stdout, stderr := measure(t, dir, "auto")
		assert.Equal(t, exitError, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "Error: --commit-sha auto needs a Git working tree")
		assert.NotContains(t, stderr, "Reading network caps", "it fails before any network call")
	})
}
