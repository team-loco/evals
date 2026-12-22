package main

import (
	"bufio"
	"fmt"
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
	t.Setenv("HOME", d)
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
printf '%s\n' "$*" >> "$CALLS"
case "$input" in
 *DO_NOT_SEND*) exit 3 ;;
 *"@inventory/"*) printf '%s\n' "$input" > "$CALLS.map";;
 *"worker.go"*) printf '%s\n' "$input" >> "$CALLS.worker";;
 *"testing strategy"*) printf '%s\n' "$input" >> "$CALLS.strategy";;
esac
printf '%s\n' '{"params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"{\"findings\":[]}"}}}}'
printf '%s\n' '{"result":{"stopReason":"end_turn","usage":{"totalTokens":12,"inputTokens":10,"outputTokens":2}}}'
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
		git("add", "-f", "-A")
		git("-c", "user.email=test@example.org", "-c", "user.name=fixture", "commit", "-qm", "fixture")
	}
	write(filepath.Join(repo, "go.mod"), "module example.org/root")
	git("init", "-q")
	write(filepath.Join(repo, "ledger.go"), "package ledger")
	write(filepath.Join(repo, "ledger_test.go"), "package ledger // assert a database effect")
	write(filepath.Join(repo, ".hidden", "go.mod"), "module example.org/second")
	write(filepath.Join(repo, ".env"), "DO_NOT_SEND")
	write(filepath.Join(d, "go"), "#!/bin/sh\ntouch "+filepath.Join(d, "ran")+"\nexit 42\n")
	write(filepath.Join(repo, ".github", "workflows", "ci.yml"), "jobs:\n  ci:\n    runs-on: ubuntu-latest\n    steps:\n      - run: go test ./...")
	if err := os.Symlink("../adapter", filepath.Join(repo, "link.go")); err != nil {
		t.Fatal(err)
	}
	commit()
	write(filepath.Join(repo, "ledger.go"), "DO_NOT_SEND")
	sequence := 0
	run := func(ok bool, flags ...string) string {
		t.Helper()
		sequence++
		args := []string{"-out", filepath.Join(d, fmt.Sprintf("%d.json", sequence)), "-acpx", adapter, "-cache", filepath.Join(d, "cache")}
		cmd := exec.Command(bin, append(append(args, flags...), repo)...)
		cmd.Env = append(os.Environ(), "CALLS="+calls, "PATH="+d+":"+os.Getenv("PATH"))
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
	for _, s := range []string{".hidden/go.mod", "ledger_test.go", "ci.yml", "Excluded subject/link.go", "Excluded subject/.env"} {
		if !strings.Contains(plan, s) {
			t.Errorf("plan missed %q: %s", s, plan)
		}
	}
	count(0)
	if out := run(false, "-max-calls", "1"); !strings.Contains(out, "exceeds -max-calls") {
		t.Fatal(out)
	}
	count(0)
	if out := run(false, "-batch", "-max-calls", "2"); !strings.Contains(out, "5 pending reviews") {
		t.Fatal(out)
	}
	count(2)
	run(true)
	count(7)
	ci, err := os.ReadFile(calls + ".map")
	if err != nil || !strings.Contains(string(ci), "subject/.hidden/go.mod] | test candidates 0") || !strings.Contains(string(ci), "go test ./...") {
		t.Fatalf("missing nested CI evidence: %s / %v", ci, err)
	}
	evidence, err := os.ReadFile(calls + ".strategy")
	if err != nil || !strings.Contains(string(evidence), "ledger.go") || !strings.Contains(string(evidence), "ledger_test.go") || !strings.Contains(string(evidence), "assert a database effect") || !strings.Contains(string(evidence), "package ledger") || !strings.Contains(string(evidence), "go test ./...") {
		t.Fatalf("test reviewer missing context: %v", err)
	}
	if _, err := os.Stat(filepath.Join(d, "ran")); !os.IsNotExist(err) {
		t.Fatal("target CI must never run")
	}
	if out := run(true); !strings.Contains(out, "**0 known tokens** across 0 attempts") {
		t.Fatal(out)
	}
	count(7)
	write(filepath.Join(repo, "ledger.go"), "package ledger")
	write(filepath.Join(repo, ".hidden", "worker.go"), "package worker")
	commit()
	run(true)
	count(10)
	sent, err := os.ReadFile(calls + ".worker")
	if err != nil || strings.Count(string(sent), "worker.go") != 2 || strings.Contains(string(sent), "ledger.go") {
		t.Fatalf("incorrect changed module: %v %s", err, sent)
	}
	git("rm", "-q", ".hidden/worker.go")
	commit()
	run(true)
	count(10)
	run(true, "-refresh")
	count(17)
	run(true, "-epoch", "different assumptions")
	count(24)
	run(true, "-ttl", "0s")
	count(31)
}

func TestSplitModuleDisclosesMissingContext(t *testing.T) {
	const prefix = "abcd blob "
	var stream strings.Builder
	for _, s := range []string{strings.Repeat("x", maxBytes), "package ledger", "package ledger // effect"} {
		fmt.Fprintf(&stream, "%s%d\n%s\n", prefix, len(s), s)
	}
	var inv inventory
	err := inv.group("subject", map[string]bool{".": true}, []blob{{"a.go", "abcd"}, {"ledger.go", "abcd"}, {"ledger_test.go", "abcd"}}, bufio.NewReader(strings.NewReader(stream.String())))
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.units) != 2 || len(inv.gaps) == 0 {
		t.Fatalf("split with no explicit gap: %d units, %v", len(inv.units), inv.gaps)
	}
}
