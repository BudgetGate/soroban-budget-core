package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"github.com/stretchr/testify/require"
)

func TestTroubleshootingDocumentation(t *testing.T) {
	content, err := os.ReadFile("TROUBLESHOOTING.md")
	require.NoError(t, err)

	var documentedErrors []string
	lines := strings.Split(string(content), "\n")
	for _, line := range lines {
		if strings.HasPrefix(line, "- `") {
			parts := strings.Split(line, "`")
			if len(parts) >= 2 {
				documentedErrors = append(documentedErrors, parts[1])
			}
		}
	}

	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	var codebase []string
	for _, f := range files {
		data, err := os.ReadFile(f)
		require.NoError(t, err)
		codebase = append(codebase, string(data))
	}
	fullCode := strings.Join(codebase, " ")

	for _, errMsg := range documentedErrors {
		require.Contains(t, fullCode, errMsg, "Documented error message no longer exists in code: " + errMsg)
	}
}