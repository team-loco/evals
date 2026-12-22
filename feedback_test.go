package main

import (
	"encoding/json/v2"
	"strings"
	"testing"
)

func TestRunFeedback(t *testing.T) {
	l := testLedger(t, t.TempDir())
	if err := l.begin(nil, 1); err != nil {
		t.Fatal(err)
	}
	d := document{
		Attempts: []attempt{{Provider: "claude", Role: "resilience (private group)", Error: "invalid findings JSON"}},
		Findings: []entry{{observation: observation{Reviewer: "codex / journey (reused)"}, Challenge: &observation{finding: finding{Issue: "DISPUTED private text"}}}},
	}
	data, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.finish(data, true); err != nil {
		t.Fatal(err)
	}
	h, err := l.feedback(nil)
	if err != nil {
		t.Fatal(err)
	}
	inv := inventory{units: []*unit{{roles: []assignment{{"codex", "journey", ""}, {"claude", "resilience", ""}, {"codex", "resilience", ""}}}}}
	before, err := (options{}).tasks(inv, "")
	if err != nil {
		t.Fatal(err)
	}
	after, err := (options{history: h}).tasks(inv, "")
	if err != nil {
		t.Fatal(err)
	}
	for i, task := range after {
		if strings.Contains(task.prompt, "private") || (task.key == before[i].key) != (i == 2) {
			t.Fatalf("unexpected cross-role reuse or disclosure in %s", task.role)
		}
	}
	if _, err := l.db.Exec("UPDATE runs SET report='{}'"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.feedback(nil); err == nil {
		t.Fatal("learned from corrupted history")
	}
}

func TestChallengeImpact(t *testing.T) {
	u := &unit{name: "flow"}
	makeClaim := func(line int) *finding {
		return &finding{group: u, File: "source", Line: line, Severity: "P1", check: &finding{File: "source", Line: 10, Issue: "SUPPORTED same statement", Severity: "P2"}}
	}
	r := report{Findings: []finding{*makeClaim(10), *makeClaim(11), *makeClaim(12), *makeClaim(9)}}
	r.Findings[1].check.File = "consumer"
	r.Findings[3].File = "other"
	r.Findings[3].check.File = "other"
	r.Findings[2].check.Issue = "DISPUTED no caller"
	r.reconcile()
	a, b, c := r.Findings[0], r.Findings[1], r.Findings[2]
	if !strings.HasPrefix(r.Findings[3].check.Issue, "UNCERTAIN ") || !strings.HasPrefix(a.check.Issue, "UNCERTAIN ") || b.Severity != "P2" || b.OriginalSeverity != "P1" || c.Severity != "P1" {
		t.Fatal("failed to distinguish impact from mechanism or dissent")
	}
	if a.EvidenceGroup == "" || b.EvidenceGroup != a.EvidenceGroup || c.EvidenceGroup != "" {
		t.Fatal("chained or lost citations")
	}
}

func TestStrictJSONEnvelope(t *testing.T) {
	u := &unit{}
	answer := "{\"findings\":[]}"
	wrap := func(s string) string { return "\x60\x60\x60json\n" + s + "\n\x60\x60\x60" }
	if _, err := u.validate(wrap(answer)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{wrap(answer) + answer, wrap(answer + answer), wrap("{\"findings\":[],\"extra\":true}"), wrap("{\"findings\":[{}]}")} {
		if _, err := u.validate(bad); err == nil {
			t.Fatal("accepted invalid review", bad)
		}
	}
}

func TestFailedVersusDeferredChallenges(t *testing.T) {
	var d document
	for _, reviewer := range []string{"a", "b", "c"} {
		d.Findings = append(d.Findings, entry{Group: "flow", ChallengeFailed: reviewer != "c", observation: observation{Reviewer: reviewer, finding: finding{File: "same", Line: 4}}})
	}
	var h feedback
	h.learn(d)
	if !h.signals["a"]["trace"] || !h.signals["b"]["overlap"] || h.signals["c"] != nil {
		t.Fatal(h)
	}
}

func TestControlRetryUsesNewestOutcome(t *testing.T) {
	l := testLedger(t, t.TempDir())
	save := func(d document) {
		if err := l.begin(d.Snapshots, 1); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if err := l.finish(data, len(d.Gaps) > 0); err != nil {
			t.Fatal(err)
		}
	}
	miss := []string{"codex controls: supported counterexample=false, unexpected observation=false"}
	prior := document{Coverage: miss, Gaps: miss}
	save(prior)
	h, err := l.feedback(nil)
	if err != nil || !h.retry["codex"] {
		t.Fatal(h, err)
	}
	save(document{Snapshots: []string{"embedded evaluator build"}, Coverage: []string{"feedback · codex / release-contract · control", "codex controls: supported counterexample=true, unexpected observation=false"}})
	for range 25 {
		save(document{})
	}
	h, err = l.feedback(nil)
	if err != nil || h.retry["codex"] || !h.signals["codex / "+calibrationRole]["control"] {
		t.Fatal(h, err)
	}
	h, err = l.feedback(&prior)
	if err != nil || h.retry["codex"] || !h.signals["codex / "+calibrationRole]["control"] {
		t.Fatal(h, err)
	}
}
