package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeString(s string) func(io.Writer) error {
	return func(w io.Writer) error {
		_, err := io.WriteString(w, s)
		return err
	}
}

// names lists what is in dir, so a leftover temporary file shows up.
func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	return got
}

func TestWriteFileAtomic(t *testing.T) {
	t.Run("creates missing folders", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "a", "b", "snapshot.json")
		require.NoError(t, writeFileAtomic(path, writeString("new\n")))
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "new\n", string(got))
		assert.Equal(t, []string{"snapshot.json"}, names(t, filepath.Dir(path)), "no temporary file is left")
	})

	t.Run("replaces an existing file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "snapshot.json")
		require.NoError(t, os.WriteFile(path, []byte("old"), 0o644))
		require.NoError(t, writeFileAtomic(path, writeString("new")))
		got, _ := os.ReadFile(path)
		assert.Equal(t, "new", string(got))
		assert.Equal(t, []string{"snapshot.json"}, names(t, filepath.Dir(path)))
	})

	t.Run("a failure while writing leaves the old file and no temporary file", func(t *testing.T) {
		// A disk that fills up part way through.
		full := func(w io.Writer) error {
			_, _ = io.WriteString(w, "partial")
			return syscall.ENOSPC
		}
		path := filepath.Join(t.TempDir(), "snapshot.json")
		require.NoError(t, os.WriteFile(path, []byte("old baseline\n"), 0o644))
		err := writeFileAtomic(path, full)
		require.ErrorIs(t, err, syscall.ENOSPC)
		assert.Contains(t, err.Error(), path, "names the path")
		assert.Contains(t, err.Error(), "no space left on device", "names the cause")
		got, _ := os.ReadFile(path)
		assert.Equal(t, "old baseline\n", string(got))
		assert.Equal(t, []string{"snapshot.json"}, names(t, filepath.Dir(path)))
	})

	t.Run("a path that is a folder", func(t *testing.T) {
		dir := t.TempDir()
		err := writeFileAtomic(dir, writeString("x"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), dir)
		assert.Contains(t, err.Error(), "is a folder")
	})

	t.Run("a read-only file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "snapshot.json")
		require.NoError(t, os.WriteFile(path, []byte("old"), 0o444))
		err := writeFileAtomic(path, writeString("new"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), path)
		assert.Contains(t, err.Error(), "read-only")
		got, _ := os.ReadFile(path)
		assert.Equal(t, "old", string(got))
		assert.Len(t, names(t, filepath.Dir(path)), 1)
	})

	t.Run("a parent that is a file", func(t *testing.T) {
		dir := t.TempDir()
		blocker := filepath.Join(dir, "blocker")
		require.NoError(t, os.WriteFile(blocker, nil, 0o644))
		path := filepath.Join(blocker, "snapshot.json")
		err := writeFileAtomic(path, writeString("x"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), path)
	})

	t.Run("keeps the permissions of an existing file", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows has no permission bits beyond read-only")
		}
		path := filepath.Join(t.TempDir(), "snapshot.json")
		require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))
		require.NoError(t, os.Chmod(path, 0o600))
		require.NoError(t, writeFileAtomic(path, writeString("new")))
		st, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())
	})

	t.Run("a new file is no more readable than os.WriteFile makes it", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows has no permission bits beyond read-only")
		}
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "plain"), []byte("x"), 0o644))
		require.NoError(t, writeFileAtomic(filepath.Join(dir, "atomic"), writeString("x")))
		plain, _ := os.Stat(filepath.Join(dir, "plain"))
		atomic, _ := os.Stat(filepath.Join(dir, "atomic"))
		assert.Equal(t, plain.Mode().Perm(), atomic.Mode().Perm())
	})

	// Several runs write the same path at the same moment: one complete file is left.
	t.Run("concurrent writers", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "snapshot.json")
		const writers = 16
		contents := make([]string, writers)
		var wg sync.WaitGroup
		errs := make([]error, writers)
		for i := range writers {
			contents[i] = fmt.Sprintf("writer %d\n", i) + strings.Repeat(fmt.Sprintf("line from %d\n", i), 2000)
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = writeFileAtomic(path, writeString(contents[i]))
			}()
		}
		wg.Wait()
		for _, err := range errs {
			assert.NoError(t, err)
		}
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Contains(t, contents, string(got), "the file is exactly one writer's complete content")
		assert.Equal(t, []string{"snapshot.json"}, names(t, filepath.Dir(path)))
	})
}

func TestWriteSnapshotEndsWithNewlineAndCreatesFolders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out", "deeper", "snapshot.json")
	require.NoError(t, writeSnapshot(path, &Snapshot{SchemaVersion: CurrentSchemaVersion}))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(string(got), "}\n"), "ends with one newline: %q", got)
	assert.False(t, strings.HasSuffix(string(got), "\n\n"))
}

// Every file core writes goes through writeFileAtomic: no other code in the program may create one.
func TestNoOtherFileWrites(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	forbidden := []string{"os.WriteFile(", "os.Create(", "os.OpenFile(", "ioutil.WriteFile("}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "atomicwrite.go" {
			continue
		}
		src, err := os.ReadFile(f)
		require.NoError(t, err)
		for _, call := range forbidden {
			assert.NotContains(t, string(src), call, "%s writes a file without writeFileAtomic", f)
		}
	}
}
