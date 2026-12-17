package main

import (
	"strings"
	"testing"
)

func TestRuntimeEvidence(t *testing.T) {
	const trace = `{"resourceSpans":[
 {"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"db"}}]},"scopeSpans":[{"spans":[{"traceId":"11111111111111111111111111111111","spanId":"0000000000000002","parentSpanId":"0000000000000001","name":"DO_NOT_SEND","status":{"code":2},"startTimeUnixNano":"1000000","endTimeUnixNano":"4000000"}]}]},
 {"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"api"}}]},"scopeSpans":[{"spans":[{"traceId":"11111111111111111111111111111111","spanId":"0000000000000001"}]}]}]}`
	lines, missing, err := observations([]byte(trace))
	if err != nil || missing != 0 || len(lines) != 1 || lines[0] != "observed api -> db: 1 spans, 1 errors, p95 3.00 ms (1 timed)" {
		t.Fatalf("%v %d %v", lines, missing, err)
	}
	lines, missing, err = observations([]byte(strings.Replace(trace, "11111111", "22222222", 1)))
	if err != nil || missing != 1 || len(lines) != 0 {
		t.Fatalf("joined unrelated traces %v %v", lines, err)
	}
	if _, _, err := observations([]byte(strings.Replace(trace, "0000000000000002", "0000000000000001", 1))); err == nil {
		t.Fatal("accepted ambiguous span")
	}
}

func TestFailurePropagation(t *testing.T) {
	graph := dependencies{"checkout": {{"api"}}, "api": {{"db1", "db2"}, {"identity"}}, "db1": {}, "db2": {}, "identity": {}}
	if err := graph.validate(); err != nil {
		t.Fatal(err)
	}
	if got := graph.loss([]string{"db1"}); len(got) != 0 {
		t.Fatal("ignored failover", got)
	}
	for _, lost := range [][]string{{"db1", "db2"}, {"identity"}} {
		if strings.Join(graph.loss(lost), ",") != "api,checkout" {
			t.Fatalf("failure did not propagate for %v", lost)
		}
	}
	graph["identity"] = [][]string{{"typo"}}
	if graph.validate() == nil {
		t.Fatal("invented an undeclared dependency")
	}
}

func TestScaleAndSharedLoss(t *testing.T) {
	inv := inventory{}
	config := systemConfig{
		Requires: dependencies{"api": {{"a", "b"}}, "a": {}, "b": {}},
		Outages:  map[string][]string{"region": {"a", "b"}},
		Loads:    []loadModel{{Metric: "bytes", Fixed: 5, PerEntity: 2, Budget: 200005}},
	}
	if err := inv.simulate(config); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(inv.measurements, "\n")
	for _, want := range []string{"region removes [a b] and propagates to [api]", "at 10000 entities", "200005, budget 200005, exceeded=false", "at 1000000 entities", "20000005, budget 200005, exceeded=true"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
}

func TestSelfControls(t *testing.T) {
	inv, _, err := selfReview()
	if err != nil {
		t.Fatal(err)
	}
	var control *unit
	for _, u := range inv.units {
		if u.name == "release controls" {
			control = u
		}
	}
	if control == nil {
		t.Fatal("missing controls")
	}
	var r report
	for _, provider := range []string{"codex", "claude"} {
		r.Findings = append(r.Findings, finding{author: provider, group: control, File: "example-A", Line: 2, Issue: "checks=10 actual=1 required=0 Mixed checks publish.", check: &finding{Issue: "SUPPORTED Any accepts one pass."}})
	}
	scoreControls(&r)
	if len(r.Gaps) != 0 {
		t.Fatal(r.Gaps)
	}
	for _, invalid := range []string{"Correct line but no demonstration", "checks=11 actual=1 required=0 Wrong input", "checks=01 actual=0 required=1 Reversed outcome"} {
		bad := r.Findings[0]
		bad.Issue = invalid
		if demonstrated(bad) {
			t.Fatal("invalid counterexample credited")
		}
	}
	r.Findings[0].check.Issue = "DISPUTED Incorrect"
	scoreControls(&r)
	if len(r.Gaps) != 1 {
		t.Fatal("disputed control received credit")
	}
	r.Gaps = nil
	r.Findings[0].File = "example-B"
	scoreControls(&r)
	if len(r.Gaps) != 1 || !strings.Contains(r.Gaps[0], "supported counterexample=false, unexpected observation=true") {
		t.Fatal("miss and false positive went unnoticed")
	}
}
