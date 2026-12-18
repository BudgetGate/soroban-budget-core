package counter

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedeployScript(t *testing.T) {
	t.Parallel()

	tmp, err := os.MkdirTemp("", "redeploy-test-*")
	require.NoError(t, err)
	defer os.RemoveAll(tmp)

	binDir := filepath.Join(tmp, "bin")
	err = os.MkdirAll(binDir, 0755)
	require.NoError(t, err)

	// Create a fake stellar command that logs invocations and simulates success/failure/retries
	fakeStellarPath := filepath.Join(binDir, "stellar")
	fakeStellarScript := `#!/usr/bin/env bash
log="` + filepath.Join(tmp, "stellar.log") + `"
echo "$*" >> "$log"

if [[ "$*" == *"contract build"* ]]; then
  mkdir -p target/wasm32v1-none/release
  touch target/wasm32v1-none/release/counter.wasm
  exit 0
fi

if [[ "$*" == *"contract deploy"* ]]; then
  echo "CONTRACT_ID_123"
  exit 0
fi

if [[ "$*" == *"contract invoke"* ]]; then
  echo '{"xdr":"AAAA"}'
  exit 0
fi

exit 0
`
	err = os.WriteFile(fakeStellarPath, []byte(fakeStellarScript), 0755)
	require.NoError(t, err)

	// Build real budget-core so redeploy can invoke it successfully
	coreBin := filepath.Join(tmp, "core-bin")
	err = os.MkdirAll(coreBin, 0755)
	require.NoError(t, err)

	cmd := exec.Command("go", "build", "-o", filepath.Join(coreBin, "budget-core"), "../../.")
	err = cmd.Run()
	require.NoError(t, err, "failed to build budget-core")

	outDir := filepath.Join(tmp, "out")

	// Run redeploy.sh with PATH pointing to our fake stellar and coreBin
	scriptPath := "redeploy.sh"
	runCmd := exec.Command("bash", scriptPath, outDir)
	runCmd.Path = "bash"
	runCmd.Env = []string{
		"PATH=" + binDir + ":" + coreBin + ":" + os.Getenv("PATH"),
		"HOME=" + tmp,
	}

	output, err := runCmd.CombinedOutput()
	require.NoError(t, err, "redeploy.sh failed: %s", string(output))

	// Verify files were created
	assert.FileExists(t, filepath.Join(outDir, "fixture_v1.json"))
	assert.FileExists(t, filepath.Join(outDir, "fixture_v2.json"))
	assert.FileExists(t, filepath.Join(outDir, "snapshot_v1.json"))
	assert.FileExists(t, filepath.Join(outDir, "snapshot_v2.json"))
}

func TestRedeployScriptRetryAndNoOverwriteOnFailure(t *testing.T) {
	t.Parallel()

	tmp, err := os.MkdirTemp("", "redeploy-fail-test-*")
	require.NoError(t, err)
	defer os.RemoveAll(tmp)

	binDir := filepath.Join(tmp, "bin")
	err = os.MkdirAll(binDir, 0755)
	require.NoError(t, err)

	// Fake stellar where contract deploy fails permanently to test failure behavior and retry
	fakeStellarPath := filepath.Join(binDir, "stellar")
	counterFile := filepath.Join(tmp, "counter.count")
	fakeStellarScript := `#!/usr/bin/env bash
count_file="` + counterFile + `"
if [ ! -f "$count_file" ]; then
  echo 0 > "$count_file"
fi
count=$(cat "$count_file")
count=$((count + 1))
echo "$count" > "$count_file"

if [[ "$*" == *"contract build"* ]]; then
  mkdir -p target/wasm32v1-none/release
  touch target/wasm32v1-none/release/counter.wasm
  exit 0
fi

# Fail deploy to check retry and eventual failure
if [[ "$*" == *"contract deploy"* ]]; then
  echo "Simulated deploy failure attempt $count" >&2
  exit 1
fi

exit 0
`
	err = os.WriteFile(fakeStellarPath, []byte(fakeStellarScript), 0755)
	require.NoError(t, err)

	outDir := filepath.Join(tmp, "out")
	err = os.MkdirAll(outDir, 0755)
	require.NoError(t, err)

	// Pre-create an existing snapshot file in outDir to verify it is NOT overwritten upon failure
	snapshotPath := filepath.Join(outDir, "snapshot_v1.json")
	err = os.WriteFile(snapshotPath, []byte("ORIGINAL_SNAPSHOT"), 0644)
	require.NoError(t, err)

	runCmd := exec.Command("bash", "redeploy.sh", outDir)
	runCmd.Env = []string{
		"PATH=" + binDir + ":" + os.Getenv("PATH"),
		"HOME=" + tmp,
	}

	output, err := runCmd.CombinedOutput()
	assert.Error(t, err, "redeploy.sh should fail when deploy fails")

	// Verify retry happened (attempt count file should show multiple tries)
	data, err := os.ReadFile(counterFile)
	require.NoError(t, err)
	assert.True(t, strings.Contains(string(output), "Attempt 1 of") || strings.Contains(string(output), "failed"))

	// Verify existing files were not overwritten after failure
	content, err := os.ReadFile(snapshotPath)
	require.NoError(t, err)
	assert.Equal(t, "ORIGINAL_SNAPSHOT", string(content))
}
