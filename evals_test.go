package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestMixedModelUsageAndIncompleteRetry(t *testing.T) {
	// Snapshots are cumulative. The main usage is included in model_usage.
	stream := `{"params":{"update":{"sessionUpdate":"usage_update","cost":{"amount":0.03,"currency":"USD"}}}}
{"params":{"update":{"sessionUpdate":"usage_update","cost":{"amount":0.09,"currency":"USD"}}}}
{"result":{"stopReason":"end_turn","usage":{"totalTokens":100,"inputTokens":80,"outputTokens":20},"_meta":{"quota":{"model_usage":[{"model":"main","token_count":{"inputTokens":60,"cachedInputTokens":10,"cachedWriteTokens":10,"outputTokens":20,"totalTokens":100}},{"model":"helper","token_count":{"inputTokens":15,"outputTokens":5,"totalTokens":20}}]}}}}`
	first := attempt{Provider: "claude", Role: "review", Number: 1, Error: "invalid findings"}
	if _, err := first.consume(strings.NewReader(stream)); err != nil {
		t.Fatal(err)
	}
	r := report{Attempts: []attempt{first, {Provider: "claude", Role: "review", Number: 2}}}
	var b bytes.Buffer
	if err := r.print(&b, map[string]rate{"main": {1, 2, 3, 4}}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"120 known tokens", "1 attempts missing", "$0.090000 (1/2 attempts)", "$0.000190 (1/2 known model rows)", "review (failed)"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("missing %q in %s", want, b.String())
		}
	}
}

func TestNeverAcceptPartialProviderResponse(t *testing.T) {
	for _, s := range []string{
		`{"params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"{}"}}}}`,
		`{"result":{"stopReason":"cancelled"}}`,
		`{"result":{"stopReason":"end_turn"}}{"result":{"stopReason":"end_turn"}}`,
	} {
		if _, err := new(attempt).consume(strings.NewReader(s)); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}

func TestRejectUnbackedFindings(t *testing.T) {
	sources := map[string][]string{"release": {"require all", "if any(checks)"}}
	valid := `{"findings":[{"severity":"P1","file":"release","line":2,"quote":"any(checks)","issue":"False green"}]}`
	if _, err := (&unit{sources: sources}).validate(valid); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"{}", `{"findings":null}`, valid + valid, strings.Replace(valid, "any(checks)", "(", 1), strings.Replace(valid, "any(checks)", "a", 1), strings.Replace(valid, "any(", "all(", 1), strings.Replace(valid, "release", "other", 1), strings.Replace(valid, "2", "1", 1)} {
		if _, err := (&unit{sources: sources}).validate(input); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
}

func TestDuplicateFindingsCannotEraseIssues(t *testing.T) {
	for _, key := range []string{"findings", "Findings", `find\u0069ngs`} {
		input := `{"findings":[{}],"` + key + `":[]}`
		if _, err := (&unit{}).validate(input); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
}

func TestPartialModelBreakdownCannotHideUsage(t *testing.T) {
	stream := `{"result":{"stopReason":"end_turn","usage":{"totalTokens":1000,"inputTokens":990,"outputTokens":10},"_meta":{"quota":{"model_usage":[{"model":"main","token_count":{"inputTokens":90,"outputTokens":10,"totalTokens":100}}]}}}}`
	var a attempt
	if _, err := a.consume(strings.NewReader(stream)); err != nil {
		t.Fatal(err)
	}
	if a.Models["unattributed"].Total != 1000 || len(a.Models) != 1 {
		t.Fatalf("lost or double counted usage: %v", a.Models)
	}
}

func TestIncompleteUsageRemainsUnknown(t *testing.T) {
	for _, raw := range []string{
		`{"result":{"stopReason":"end_turn","usage":{}}}`,
		`{"result":{"stopReason":"end_turn","usage":{"totalTokens":1000,"inputTokens":900,"outputTokens":10},"_meta":{"quota":{"model_usage":[{"model":"main","token_count":{"inputTokens":90,"outputTokens":10,"totalTokens":100}}]}}}}`,
	} {
		var a attempt
		if _, err := a.consume(strings.NewReader(raw)); err != nil {
			t.Fatal(err)
		}
		if len(a.Models) > 0 {
			t.Errorf("reported inconsistent usage as known: %v", a.Models)
		}
	}
}

func TestUnmatchedRatesAreVisible(t *testing.T) {
	r := report{Attempts: []attempt{{Models: map[string]tokens{"new-model": {Input: 100, Total: 100}}}}}
	var b bytes.Buffer
	if err := r.print(&b, map[string]rate{"other": {}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Rate-card cost unknown") {
		t.Error("missing rate card silently ignored")
	}
}

func TestStreamLimitDoesNotHideSecondTerminalEvent(t *testing.T) {
	terminal := `{"result":{"stopReason":"end_turn"}}`
	if _, err := new(attempt).consumeBounded(strings.NewReader(terminal+terminal), int64(len(terminal))); err == nil {
		t.Fatal("accepted truncated stream")
	}
	if _, err := new(attempt).consumeBounded(strings.NewReader(terminal), int64(len(terminal))); err != nil {
		t.Fatal(err)
	}
}

func TestRejectDuplicateProviderMessage(t *testing.T) {
	stream := `{"params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"lost issue","text":"{}"}}}}
{"result":{"stopReason":"end_turn"}}`
	if _, err := new(attempt).consume(strings.NewReader(stream)); err == nil {
		t.Fatal("accepted ambiguous ACP message")
	}
}

func TestNoTextAfterTerminal(t *testing.T) {
	stream := `{"result":{"stopReason":"end_turn"}}{"params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"late"}}}}`
	if _, err := new(attempt).consume(strings.NewReader(stream)); err == nil {
		t.Fatal("accepted text after terminal")
	}
}

func TestUsageAnomaliesPreserveReview(t *testing.T) {
	for _, row := range []string{`{"model":"helper","token_count":{"inputTokens":120,"totalTokens":120}}`, `{"model":"unused","token_count":{"totalTokens":0}}`} {
		stream := `{"params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"review"}}}}
{"result":{"stopReason":"end_turn","usage":{"totalTokens":100,"inputTokens":99,"outputTokens":1},"_meta":{"quota":{"model_usage":[` + row + `]}}}}`
		var a attempt
		if msg, err := a.consume(strings.NewReader(stream)); err != nil || msg != "review" || a.Models["unattributed"].Total != 100 {
			t.Errorf("lost review or trusted ambiguous model totals: %s %v %+v", msg, err, a.Models)
		}
	}
}

func TestConflictingOutputCannotSetPrice(t *testing.T) {
	stream := `{"result":{"stopReason":"end_turn","usage":{"totalTokens":100,"inputTokens":99,"outputTokens":1},"_meta":{"quota":{"model_usage":[{"model":"paid","token_count":{"inputTokens":1,"outputTokens":99,"totalTokens":100}}]}}}}`
	var a attempt
	if _, err := a.consume(strings.NewReader(stream)); err != nil {
		t.Fatal(err)
	}
	total := (report{Attempts: []attempt{a}}).usage(map[string]rate{"paid": {Output: 100}})
	if total.EstimatedRows != 0 || total.Tokens != 100 || a.Models["unattributed"].Output != 1 {
		t.Fatalf("priced conflicting output: %+v", total)
	}
}
