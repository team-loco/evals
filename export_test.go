package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestChallengeBudgetHistory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX adapter")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "adapter")
	calls := filepath.Join(dir, "calls")
	t.Setenv("CALLS", calls)
	script := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$CALLS"
case "$*" in *" codex exec") if [ ! -f "$CALLS.retry" ]; then touch "$CALLS.retry"; exit 1; fi ;; esac
grep -q "False success" || exit 1
printf '%s\n' '{"params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"{\"findings\":[{\"severity\":\"P1\",\"file\":\"release\",\"line\":1,\"quote\":\"contract\",\"issue\":\"DISPUTED A passing guard runs first.\"}]}"}}}}'
printf '%s\n' '{"result":{"stopReason":"end_turn","usage":{"totalTokens":25,"inputTokens":20,"outputTokens":5}}}'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	o := options{bin: bin, cache: dir, ttl: time.Hour, store: testLedger(t, dir)}
	u := &unit{name: "sample", sources: map[string][]string{"release": {"contract", "any(checks)", "private source"}}}
	f := finding{author: "codex", group: u, provider: "codex / architecture", Severity: "P1", File: "release", Line: 2, Quote: "any(checks)", Issue: "False success"}
	run := func(limit int, previous *document, name string) document {
		t.Helper()
		r := report{Findings: []finding{f}}
		o.limit = limit
		o.store.run = ""
		if err := o.challenge(t.Context(), &r, ""); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, name)
		if err := r.export(inventory{}, nil, file, previous); err != nil {
			t.Fatal(err)
		}
		if err := r.export(inventory{}, nil, file, nil); err == nil {
			t.Fatal("overwrote existing report")
		}
		raw, err := os.ReadFile(file)
		if err != nil || strings.Contains(string(raw), "private source") {
			t.Fatalf("raw input leaked or absent report: %v", err)
		}
		info, err := os.Stat(file)
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatalf("report must be private: %v", err)
		}
		d, err := readBaseline(file)
		if err != nil || len(d.Findings) != 1 || d.Findings[0].Issue != "False success" {
			t.Fatalf("lost claim: %v %+v", err, d)
		}
		return d
	}
	partial := run(0, nil, "first")
	if !partial.Partial || len(partial.Attempts) != 0 || partial.Findings[0].Challenge != nil {
		t.Fatal("budget failure hidden")
	}
	full := run(1, &partial, "second")
	check := full.Findings[0].Challenge
	if full.Partial || check == nil || check.File != "release" || check.Line != 1 || !strings.HasPrefix(check.Issue, "DISPUTED ") || full.Usage.Tokens != 25 {
		t.Fatalf("challenge missing: %+v", full)
	}
	u.sources["release"] = []string{"contract", "new line", "any(checks)", "private source"}
	f.Line = 3
	replay := run(0, &full, "third")
	if !replay.Partial || replay.Findings[0].Comparison != "Seen before" {
		t.Fatal("changed citation must invalidate verdict but preserve anchor")
	}
	u.sources["release"] = []string{"contract", "any(checks)", "private source"}
	f.Line = 2
	replay = run(0, &full, "fourth")
	if replay.Partial || replay.Reused != 1 || replay.Usage.Tokens != 0 || replay.Findings[0].Challenge == nil {
		t.Fatal("challenge replay charged or lost")
	}
	f.Quote = "checks"
	changed := run(0, &full, "fifth")
	if changed.Findings[0].Comparison != "New anchor" || len(changed.Unobserved) != 1 || !strings.Contains(changed.Unobserved[0], "False success") {
		t.Fatalf("lost changed anchor %+v", changed)
	}
	f.author = "claude"
	o.retry = true
	o.limit = 3
	o.store.run = ""
	other := f
	other.Issue = "A different claim"
	r := report{Attempts: []attempt{{Provider: "claude"}}, Findings: []finding{f, f, other}}
	if err := o.challenge(t.Context(), &r, ""); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(calls)
	if err != nil || strings.Count(string(log), " claude exec") != 1 || strings.Count(string(log), " codex exec") != 2 || len(r.Attempts) != 3 || r.Findings[0].check == nil || r.Findings[1].check == nil || r.Findings[2].check != nil || len(r.Gaps) == 0 {
		t.Fatalf("shared cap or cross-provider retry broken: %v %s %+v", err, log, r)
	}
	o.limit = 2
	o.refresh = true
	r = report{Attempts: []attempt{{Provider: "claude"}}, Findings: []finding{f}}
	if err := o.challenge(t.Context(), &r, ""); err != nil {
		t.Fatal(err)
	}
	if len(r.Attempts) != 1 || len(r.Gaps) != 1 || !strings.Contains(r.Gaps[0], "increase") {
		t.Fatalf("non-resumable challenge must explain the limit: %v", r.Gaps)
	}
}

func TestBoundaryPackets(t *testing.T) {
	files := map[string][]string{"a": {strings.Repeat("a", 45000)}, "b": {strings.Repeat("b", 45000)}, "c": {strings.Repeat("c", 45000)}, "d": {strings.Repeat("d", 45000)}}
	var inv inventory
	inv.boundary("edge", files, []string{"a", "b"}, []string{"c", "d"})
	if len(inv.units) != 2 || len(inv.gaps) != 1 {
		t.Fatalf("split not disclosed %+v", inv)
	}
	for _, u := range inv.units {
		if (u.sources["a"] == nil && u.sources["b"] == nil) || (u.sources["c"] == nil && u.sources["d"] == nil) {
			t.Fatal("one-sided comparison")
		}
		for k := range u.sources {
			delete(files, k)
		}
	}
	if len(files) != 0 {
		t.Fatal("dropped a file from the comparison")
	}
}

func TestExperimentThreshold(t *testing.T) {
	maxValue := 50.
	e := experiment{Name: "load", Protocol: "same hardware, 100 clients", Metric: "ms", Max: &maxValue, Baseline: []float64{90, 10, 1}, Candidate: []float64{55, 100, 51, 1}}
	var inv inventory
	if err := inv.experiments([]experiment{e}); err != nil || len(inv.measurements) != 1 || !strings.Contains(inv.measurements[0], "10 -> 53, maximum 50, exceeded=true") {
		t.Fatalf("%v %v", err, inv.measurements)
	}
	e.Baseline = nil
	if inv.experiments([]experiment{e}) == nil {
		t.Fatal("allowed missing baseline")
	}
}
