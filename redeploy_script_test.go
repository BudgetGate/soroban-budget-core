package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// testdata/counter/redeploy.sh is run with fake stellar, go, budget-core and sleep commands, on a
// copy of the counter folder, so these tests need neither the network nor a Rust toolchain. The
// Go tool skips folders named testdata, so the test lives here.

// fakeStellar logs each call and plays the part of the stellar CLI. The version being deployed
// is the content of contracts/counter/src/lib.rs (the copies hold "v1" and "v2"). FAIL_DEPLOY
// is "<version>:<count>": that many deploys of that version fail before one succeeds.
const fakeStellar = `#!/usr/bin/env bash
echo "stellar $*" >> "$LOG"
version="$(cat contracts/counter/src/lib.rs)"
case "$1 $2" in
  "keys ls") exit 0 ;;
  "contract deploy")
    if [ "${FAIL_DEPLOY%%:*}" = "$version" ]; then
      n="$(cat "$STATE/deploys-$version" 2>/dev/null || echo 0)"
      echo $((n + 1)) > "$STATE/deploys-$version"
      if [ "$n" -lt "${FAIL_DEPLOY##*:}" ]; then exit 1; fi
    fi
    echo "C_$version" ;;
  "contract invoke") echo "XDR_$version" ;;
esac
exit 0
`

// fakeGo writes a fake budget-core where go build -o says. The fake core writes the snapshot it
// is asked for, holding the fixture it measured, and exits CORE_V1_EXIT for v1 and CORE_V2_EXIT
// for v2 (default 0 and 1, as the real one does).
const fakeGo = `#!/usr/bin/env bash
echo "go $*" >> "$LOG"
while [ "$#" -gt 0 ]; do
  if [ "$1" = "-o" ]; then out="$2"; fi
  shift
done
cat > "$out" <<'CORE'
#!/usr/bin/env bash
echo "budget-core $*" >> "$LOG"
while [ "$#" -gt 0 ]; do
  case "$1" in
    --fixture) fixture="$2" ;;
    --output-json) snapshot="$2" ;;
  esac
  shift
done
echo "snapshot of $(cat "$fixture")" > "$snapshot"
case "$fixture" in
  *fixture_v1.json) exit "${CORE_V1_EXIT:-0}" ;;
  *) exit "${CORE_V2_EXIT:-1}" ;;
esac
CORE
chmod +x "$out"
`

const fakeSleep = `#!/usr/bin/env bash
echo "sleep $*" >> "$LOG"
`

var redeployOutputs = []string{"fixture_v1.json", "fixture_v2.json", "snapshot_v1.json", "snapshot_v2.json"}

type redeployRun struct {
	err    error
	output string
	log    []string
	dir    string // the copy of testdata/counter
	out    string // the output folder, seeded with "old <name>" files
}

func runRedeploy(t *testing.T, env ...string) redeployRun {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	script, err := os.ReadFile(filepath.Join("testdata", "counter", "redeploy.sh"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "testdata", "counter")
	src := filepath.Join(dir, "contracts", "counter", "src")
	bin := filepath.Join(root, "bin")
	state := filepath.Join(root, "state")
	out := filepath.Join(root, "out")
	for _, d := range []string{src, bin, state, out} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(dir, "redeploy.sh"): string(script),
		filepath.Join(src, "lib_v1.rs"):   "v1",
		filepath.Join(src, "lib_v2.rs"):   "v2",
		filepath.Join(src, "lib.rs"):      "v1",
		filepath.Join(bin, "stellar"):     fakeStellar,
		filepath.Join(bin, "go"):          fakeGo,
		filepath.Join(bin, "sleep"):       fakeSleep,
	}
	for _, name := range redeployOutputs {
		files[filepath.Join(out, name)] = "old " + name
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	logPath := filepath.Join(root, "log")
	cmd := exec.Command(bash, filepath.Join(dir, "redeploy.sh"), out)
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"LOG="+logPath, "STATE="+state)
	cmd.Env = append(cmd.Env, env...)
	output, err := cmd.CombinedOutput()
	logText, _ := os.ReadFile(logPath)
	var log []string
	for _, line := range strings.Split(strings.TrimSpace(string(logText)), "\n") {
		if line != "" {
			log = append(log, line)
		}
	}
	return redeployRun{err: err, output: string(output), log: log, dir: dir, out: out}
}

// steps keeps the first two words of each logged call, without the paths that differ per run.
func (r redeployRun) steps() []string {
	steps := make([]string, len(r.log))
	for i, line := range r.log {
		words := strings.Fields(line)
		if len(words) > 3 {
			words = words[:3]
		}
		if words[0] == "budget-core" {
			words = words[:1]
			if strings.Contains(line, "fixture_v2.json") {
				words = append(words, "v2")
			} else {
				words = append(words, "v1")
			}
		}
		steps[i] = strings.Join(words, " ")
	}
	return steps
}

func (r redeployRun) file(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.out, name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func (r redeployRun) checkRestored(t *testing.T) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, "contracts", "counter", "src", "lib.rs"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "v1" {
		t.Errorf("lib.rs after the run = %q, want v1's source restored", b)
	}
}

func skipRedeployOnWindows(t *testing.T) {
	t.Helper()
	// On Windows the bash on PATH may be WSL's, which cannot run these fakes; Linux and macOS CI
	// cover the script.
	if runtime.GOOS == "windows" {
		t.Skip("redeploy.sh is tested on Linux and macOS")
	}
}

func TestRedeployScriptWritesEverythingInOrder(t *testing.T) {
	skipRedeployOnWindows(t)
	// The first deploy of v1 fails, so the retry is covered too.
	r := runRedeploy(t, "FAIL_DEPLOY=v1:1")
	if r.err != nil {
		t.Fatalf("redeploy.sh failed: %v\n%s", r.err, r.output)
	}
	deploy := func(attempts int) []string {
		steps := []string{"stellar contract build"}
		for i := 0; i < attempts; i++ {
			if i > 0 {
				steps = append(steps, "sleep 15")
			}
			steps = append(steps, "stellar contract deploy")
		}
		return append(steps, "stellar contract extend", "stellar contract extend", "stellar contract invoke")
	}
	want := []string{"stellar keys ls", "stellar keys generate"}
	want = append(want, deploy(2)...)
	want = append(want, deploy(1)...)
	want = append(want, "go build -o", "budget-core v1", "budget-core v2")
	if got := r.steps(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("steps:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for name, want := range map[string]string{
		"fixture_v1.json":  `[{"name":"bump","fixture_id":"counter_bump","xdr":"XDR_v1"}]`,
		"fixture_v2.json":  `[{"name":"bump","fixture_id":"counter_bump","xdr":"XDR_v2"}]`,
		"snapshot_v1.json": `snapshot of [{"name":"bump","fixture_id":"counter_bump","xdr":"XDR_v1"}]`,
		"snapshot_v2.json": `snapshot of [{"name":"bump","fixture_id":"counter_bump","xdr":"XDR_v2"}]`,
	} {
		if got := r.file(t, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	r.checkRestored(t)
}

func TestRedeployScriptChangesNothingAfterAFailedStep(t *testing.T) {
	skipRedeployOnWindows(t)
	tests := []struct {
		name string
		env  []string
		// The last step that must have run, and how many deploys (v1 and v2) were tried.
		last    string
		deploys int
	}{
		{"v2 deploy fails three times", []string{"FAIL_DEPLOY=v2:3"}, "stellar contract deploy", 4},
		{"measuring v1 fails", []string{"CORE_V1_EXIT=2"}, "budget-core v1", 2},
		{"v2 does not regress", []string{"CORE_V2_EXIT=0"}, "budget-core v2", 2},
		{"measuring v2 fails", []string{"CORE_V2_EXIT=2"}, "budget-core v2", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runRedeploy(t, tt.env...)
			if r.err == nil {
				t.Fatalf("redeploy.sh exited 0, want a failure\n%s", r.output)
			}
			steps := r.steps()
			if got := steps[len(steps)-1]; got != tt.last {
				t.Errorf("last step = %q, want %q (steps: %q)", got, tt.last, steps)
			}
			if got := strings.Count(strings.Join(steps, "\n"), "stellar contract deploy"); got != tt.deploys {
				t.Errorf("%d deploys, want %d (steps: %q)", got, tt.deploys, steps)
			}
			for _, name := range redeployOutputs {
				if got := r.file(t, name); got != "old "+name {
					t.Errorf("%s = %q after a failed run, want it unchanged", name, got)
				}
			}
			r.checkRestored(t)
		})
	}
}
