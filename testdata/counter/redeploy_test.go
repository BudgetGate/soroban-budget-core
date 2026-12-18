package counter

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRedeployScriptBehavior(t *testing.T) {
	tmp, err := os.MkdirTemp("", "redeploy-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmp)

	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Create fake stellar command that logs calls and succeeds or fails appropriately
	fakeStellar := filepath.Join(binDir, "stellar")
	stellarScript := `#!/usr/bin/env bash
echo "STELLAR ARGS: $@"
if [[ "$*" == *"deploy"* ]]; then
  echo "CB25JABCDE" 
  exit 0
fi
exit 0
`
	if err := os.WriteFile(fakeStellar, []byte(stellarScript), 0755); err != nil {
		t.Fatal(err)
	}

	// Create fake budget-core command
	fakeCore := filepath.Join(binDir, "budget-core")
	coreScript := `#!/usr/bin/env bash
exit 0
`
	if err := os.WriteFile(fakeCore, []byte(coreScript), 0755); err != nil {
		t.Fatal(err)
	}

	pathEnv := binDir + ":" + os.Getenv("PATH")

	cmd := exec.Command("bash", "redeploy.sh", tmp)
	cmd.Env = append(os.Environ(), "PATH="+pathEnv)
	// Run from testdata/counter directory
	cmd.Dir = "."

	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("redeploy.sh failed: %v\nOutput:\n%s", err, string(output))
	}

	if _, err := os.Stat(filepath.Join(tmp, "fixture_v1.json")); err != nil {
		t.Errorf("expected fixture_v1.json to be written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "snapshot_v1.json")); err != nil {
		t.Errorf("expected snapshot_v1.json to be written: %v", err)
	}
}
