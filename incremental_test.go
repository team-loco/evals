package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestIncrementalReview(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	d := t.TempDir()
	repo := filepath.Join(d, "subject")
	bin := filepath.Join(d, "evals")
	adapter := filepath.Join(d, "adapter")
	calls := filepath.Join(d, "calls")
	if b, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(adapter, `#!/bin/sh
set -eu
input=$(cat)
case "$input" in
 *DO_NOT_SEND*) exit 3 ;;
esac
printf '%s\\n' "$*" >> "$CALLS"
case "$input" in
 *"testing strategy"*) printf '%s\\n' "$input" > "$CALLS.strategy";;
esac
printf '%s\\n' '{"params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"{\\"findings\\":[]}"}}}}'
printf '%s\\n' '{"result":{"stopReason":"end_turn","usage":{"totalTokens":12,"inputTokens":10,"outputTokens":2}}}'
`)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
	}
	commit := func() {
		git("add", "-A")
		git("-c", "user.email=test@example.org", "-c", "user.name=fixture", "commit", "-qm", "fixture")
	}
	write(filepath.Join(repo, "go.mod"), "module example.org/root")
	git("init", "-q")
	write(filepath.Join(repo, "ledger.go"), "package ledger")
	write(filepath.Join(repo, "ledger_test.go"), "package ledger // assert a database effect")
	write(filepath.Join(repo, ".hidden", "go.mod"), "module example.org/second")
	write(filepath.Join(repo, ".env"), "DO_NOT_SEND")
	write(filepath.Join(repo, ".github", "workflows", "ci.yml"), "run: touch "+filepath.Join(d, "ran"))
	if err := os.Symlink("../adapter", filepath.Join(repo, "link.go")); err != nil {
		t.Fatal(err)
	}
	commit()
	write(filepath.Join(repo, "ledger.go"), "DO_NOT_SEND")
	run := func(ok bool, flags ...string) string {
		t.Helper()
		args := []string{"-acpx", adapter, "-cache", filepath.Join(d, "cache")}
		cmd := exec.Command(bin, append(append(args, flags...), repo)...)
		cmd.Env = append(os.Environ(), "CALLS="+calls)
		b, err := cmd.CombinedOutput()
		if ok != (err == nil) {
			t.Fatalf("run %v: %v %s", flags, err, b)
		}
		return string(b)
	}
	count := func(want int) {
		t.Helper()
		b, err := os.ReadFile(calls)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if got := strings.Count(string(b), "\n"); got != want {
			t.Fatalf("expected %d calls, got %d", want, got)
		}
	}
	plan := run(true, "-plan")
	for _, s := range []string{".hidden/go.mod", "ledger_test.go", "ci.yml", "link.go", ".env"} {
		if !strings.Contains(plan, s) {
			t.Errorf("plan missed %q: %s", s, plan)
		}
	}
	count(0)
	run(false, "-max-calls", "1")
	count(0)
	run(true)
	count(5)
	evidence, err := os.ReadFile(calls + ".strategy")
	if err != nil || !strings.Contains(string(evidence), "ledger.go") || !strings.Contains(string(evidence), "ledger_test.go") || !strings.Contains(string(evidence), "ci.yml") {
		t.Fatalf("test reviewer missing context: %v", err)
	}
	if _, err := os.Stat(filepath.Join(d, "ran")); !os.IsNotExist(err) {
		t.Fatal("target CI must never run")
	}
	if out := run(true); !strings.Contains(out, "0 known tokens") {
		t.Fatal(out)
	}
	count(5)
	write(filepath.Join(repo, "ledger.go"), "package ledger")
	write(filepath.Join(repo, ".hidden", "worker.go"), "package worker")
	commit()
	run(true)
	count(7)
	git("rm", "-q", ".hidden/worker.go")
	commit()
	run(true)
	count(7)
	run(true, "-refresh")
	count(12)
}
