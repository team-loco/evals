package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Exercise the actual CLI without giving CI credentials or contacting a provider.
// A valid review must survive the other reviewer's failure.
func TestPartialReportKeepsBothAttempts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX test adapter")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "evals")
	if data, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	t.Setenv("HOME", dir)
	adapter := filepath.Join(dir, "acpx")
	script := `#!/bin/sh
set -eu
cat >/dev/null
case "$*" in
  *" codex exec") echo '{"params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"{\\"findings\\":[{\\"severity\\":\\"P1\\",\\"file\\":\\"testdata/broken.txt\\",\\"line\\":3,\\"quote\\":\\"any(checks)\\",\\"issue\\":\\"False success\\"}]}"}}}}' ;;
  *" claude exec") echo '{"params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"{}"}}}}' ;;
  *) exit 2 ;;
esac
echo '{"result":{"stopReason":"end_turn","usage":{"totalTokens":25,"inputTokens":20,"outputTokens":5}}}'
`
	if err := os.WriteFile(adapter, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	args := []string{"-acpx", adapter, "-cache", filepath.Join(dir, "cache"), "-retry", "testdata/broken.txt"}
	args = append([]string{"-out", filepath.Join(dir, "first.json")}, args...)
	cmd := exec.Command(bin, args...)
	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("malformed review reported success")
	}
	for _, expected := range []string{"Partial review", "P1 · testdata/broken.txt:3", "False success", "claude reliability review failed", "75 known tokens", "3 attempts"} {
		if !strings.Contains(string(output), expected) {
			t.Fatalf("missing %q in %s", expected, output)
		}
	}

	recovered := strings.Replace(script, `"text":"{}"`, `"text":"{\"findings\":[]}"`, 1)
	if err := os.WriteFile(adapter, []byte(recovered), 0700); err != nil {
		t.Fatal(err)
	}
	first, err := readBaseline(args[1])
	if err != nil || !first.Partial || len(first.Attempts) != 3 || first.Usage.Tokens != 75 || len(first.Findings) != 1 {
		t.Fatalf("bad partial export: %v %+v", err, first)
	}
	args[1] = filepath.Join(dir, "second.json")
	output, err = exec.Command(bin, args...).CombinedOutput()
	if err != nil || !strings.Contains(string(output), "False success") || !strings.Contains(string(output), "**25 known tokens** across 1 attempts") || !strings.Contains(string(output), "1 reused reviews") {
		t.Fatalf("expected cached evidence and one recovery: %v %s", err, output)
	}
}
