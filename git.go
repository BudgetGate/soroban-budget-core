package main

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// detectGitCommit retrieves the current Git commit hash and appends "-dirty" if there are uncommitted changes.
func detectGitCommit(stderr io.Writer) (string, error) {
	if _, err := exec.LookPath("git"); err != nil {
		fmt.Fprintln(stderr, "git is not installed or not found on PATH")
		return "", fmt.Errorf("git is not installed or not found on PATH")
	}

	cmd := exec.Command("git", "rev-parse", "--is-inside-work-tree")
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(stderr, "not inside a git repository")
		return "", fmt.Errorf("not inside a git repository")
	}

	hashCmd := exec.Command("git", "rev-parse", "HEAD")
	hashOut, err := hashCmd.Output()
	if err != nil {
		fmt.Fprintf(stderr, "failed to determine git commit hash: %v\n", err)
		return "", fmt.Errorf("failed to determine git commit hash: %w", err)
	}
	hash := strings.TrimSpace(string(hashOut))

	dirtyCmd := exec.Command("git", "status", "--porcelain")
	dirtyOut, err := dirtyCmd.Output()
	if err != nil {
		fmt.Fprintf(stderr, "failed to check git status: %v\n", err)
		return "", fmt.Errorf("failed to check git status: %w", err)
	}

	if len(bytes.TrimSpace(dirtyOut)) > 0 {
		hash += "-dirty"
	}

	return hash, nil
}
