package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// commitSHAAuto is the --commit-sha value that records the working directory's Git commit.
const commitSHAAuto = "auto"

// dirtySuffix marks a commit_sha whose working tree had uncommitted changes to tracked files,
// as git describe --dirty does, so the snapshot does not claim to be that clean commit.
const dirtySuffix = "-dirty"

// gitCommit returns the commit checked out in dir, with dirtySuffix when a tracked file differs
// from it (staged or not). Untracked files do not count, as for git describe --dirty. Git not
// installed, a folder outside a repository and a repository without commits are errors.
func gitCommit(ctx context.Context, dir string) (string, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return "", errors.New("--commit-sha auto needs Git, which was not found on PATH; pass the commit with --commit-sha <sha> instead")
	}
	if out, err := runGit(ctx, dir, "rev-parse", "--is-inside-work-tree"); err != nil || out != "true" {
		where := dir
		if abs, err := filepath.Abs(dir); err == nil {
			where = abs
		}
		return "", fmt.Errorf("--commit-sha auto needs a Git working tree, and %s is not in one; pass the commit with --commit-sha <sha> instead", where)
	}
	sha, err := runGit(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", errors.New("--commit-sha auto: the repository has no commit yet")
	}
	status, err := runGit(ctx, dir, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return "", fmt.Errorf("--commit-sha auto: git status failed: %w", err)
	}
	if status != "" {
		sha += dirtySuffix
	}
	return sha, nil
}

// runGit runs git in dir and returns its output without surrounding space. An error carries
// git's first line of stderr.
func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if line, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n"); line != "" {
			return "", fmt.Errorf("%w: %s", err, line)
		}
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}
