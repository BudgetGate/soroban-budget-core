package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"
)

// writeFileAtomic writes a file so that a reader, or a later run after a crash, sees either the old
// content or the new content, never a partial file. Every file core writes goes through it.
//
// The content is written to a temporary file in the same folder, flushed to disk, and renamed over
// path. Missing parent folders are created. An existing file keeps its permissions; a new file gets
// 0644 minus the umask, as os.WriteFile would give it. On any failure the old file is untouched and
// the temporary file is removed. Every error names path and the cause.
func writeFileAtomic(path string, write func(io.Writer) error) (err error) {
	perm := fs.FileMode(0o644)
	switch st, statErr := os.Stat(path); {
	case statErr == nil && st.IsDir():
		return fmt.Errorf("%s is a folder, not a file", path)
	case statErr == nil && st.Mode().Perm()&0o222 == 0:
		return fmt.Errorf("%s is read-only", path)
	case statErr == nil:
		perm = st.Mode().Perm()
	case !errors.Is(statErr, fs.ErrNotExist):
		return fmt.Errorf("cannot inspect %s: %w", path, statErr)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("cannot create the folder of %s: %w", path, err)
	}
	tmp, err := createTempFile(dir, filepath.Base(path))
	if err != nil {
		return fmt.Errorf("cannot create a temporary file next to %s: %w", path, err)
	}
	defer func() {
		if err != nil {
			tmp.Close()
			// Best effort: the write already failed, and that error is the one reported.
			_ = os.Remove(tmp.Name())
		}
	}()
	if err = write(tmp); err != nil {
		return fmt.Errorf("cannot write %s: %w", path, err)
	}
	if err = tmp.Sync(); err != nil {
		return fmt.Errorf("cannot write %s: %w", path, err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("cannot write %s: %w", path, err)
	}
	if err = os.Chmod(tmp.Name(), perm); err != nil {
		return fmt.Errorf("cannot set the permissions of %s: %w", path, err)
	}
	if err = renameOver(tmp.Name(), path); err != nil {
		return fmt.Errorf("cannot replace %s: %w", path, err)
	}
	return nil
}

// createTempFile creates a new file next to the target. Unlike os.CreateTemp it uses mode 0666
// before the umask, like os.WriteFile, so a new file is not more or less readable than before.
func createTempFile(dir, base string) (*os.File, error) {
	for range 100 {
		name := filepath.Join(dir, "."+base+"."+strconv.FormatUint(rand.Uint64(), 36)+".tmp")
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if !errors.Is(err, fs.ErrExist) {
			return f, err
		}
	}
	return nil, errors.New("no free temporary file name")
}

// renameOver replaces newpath with oldpath. On Unix rename does it atomically. On Windows Go's
// rename replaces an existing file too (MoveFileEx with MOVEFILE_REPLACE_EXISTING), but it fails
// with an access error while another process, or another run of core renaming the same path at the
// same moment, holds the file; a few short retries let that pass.
func renameOver(oldpath, newpath string) error {
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 10
	}
	var err error
	for i := range attempts {
		if err = os.Rename(oldpath, newpath); err == nil {
			return nil
		}
		time.Sleep(time.Duration(i+1) * 5 * time.Millisecond)
	}
	return err
}
