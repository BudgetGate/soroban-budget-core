package main

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDetectGitCommit_CLI(t *testing.T) {
	var buf bytes.Buffer
	sha, err := detectGitCommit(&buf)
	if err == nil {
		assert.NotEmpty(t, sha)
	}
}
