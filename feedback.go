package main

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Historical reports select fixed instructions. Never put previous model text,
// repository names, or findings in another assignment's context.
type feedback struct {
	signals map[string]map[string]bool
	retry   map[string]bool
}

const formatHint = "Output a bare JSON object. Escape quotes and newlines inside strings. No Markdown fences, preamble, commentary or additional fields."

var coaching = map[string]string{
	"format":  formatHint,
	"trace":   "A previous claim lacked corroboration. Trace a concrete input to the actual consuming caller and observable result. Check the strongest intentional alternative and omit ungrounded claims.",
	"overlap": "Multiple observations previously cited the same location. Consolidate repetitions by underlying cause. Separate distinct consequences and avoid repeating a mechanism as another issue.",
	"control": "Evaluate every input combination against the stated contract before deciding which examples violate it. Verify both positive and negative cases.",
}

func (h *feedback) learn(d document) {
	if h.signals == nil {
		h.signals = map[string]map[string]bool{}
		h.retry = map[string]bool{}
	}
	mark := func(key, signal string) {
		if h.signals[key] == nil {
			h.signals[key] = map[string]bool{}
		}
		h.signals[key][signal] = true
	}
	for _, a := range d.Attempts {
		if a.Error == "invalid findings JSON" {
			role, _, _ := strings.Cut(a.Role, " (")
			key := a.Provider
			if a.RequestedModel != "" {
				key += ":" + a.RequestedModel
			}
			mark(key+" / "+role, "format")
		}
	}
	for _, g := range d.Gaps {
		provider, _, ok := strings.Cut(g, " controls:")
		if ok {
			mark(provider+" / "+calibrationRole, "control")
		}
	}
	// Ledger reports arrive newest first. Only the current outcome
	// decides reuse. Older misses still inform the review instructions.
	for _, line := range d.Coverage {
		provider, _, ok := strings.Cut(line, " controls:")
		if _, known := h.retry[provider]; ok && !known {
			h.retry[provider] = slices.Contains(d.Gaps, line)
			for _, key := range []string{provider + " / " + calibrationRole, provider + " / challenge"} {
				for _, signal := range retainedSignals(d.Coverage, key) {
					mark(key, signal)
				}
			}
		}
	}
	seen := map[string]string{}
	for _, f := range d.Findings {
		if f.Group == "release controls" {
			continue
		}
		key := strings.TrimSuffix(f.Reviewer, " (reused)")
		if f.Challenge == nil && !f.ChallengeFailed {
			continue
		}
		if f.Challenge == nil || !strings.HasPrefix(f.Challenge.Issue, "SUPPORTED ") {
			mark(key, "trace")
		}
		source := fmt.Sprintf("%s:%d", f.File, f.Line)
		if f.EvidenceGroup != "" {
			mark(key, "overlap")
		}
		if other, ok := seen[source]; ok {
			mark(key, "overlap")
			mark(other, "overlap")
		}
		seen[source] = key
	}
}

// Carry known control instructions forward after the original miss ages
// out. A report cannot contribute arbitrary text to a prompt.
func retainedSignals(coverage []string, key string) []string {
	for _, note := range coverage {
		names, ok := strings.CutPrefix(note, "feedback · "+key+" · ")
		if !ok {
			continue
		}
		return slices.DeleteFunc(strings.Split(names, ", "), func(s string) bool { return s != "control" && s != "format" })
	}
	return nil
}

// Bound history reads even for long-lived local workers. A baseline can seed
// a fresh cache without copying the old ledger or replaying provider calls.
func (l *ledger) feedback(previous *document) (feedback, error) {
	h := feedback{}
	if l == nil {
		if previous != nil {
			h.learn(*previous)
		}
		return h, nil
	}
	rows, err := l.db.Query(`SELECT report,checksum FROM runs WHERE rowid IN (
 SELECT rowid FROM runs WHERE report IS NOT NULL ORDER BY rowid DESC LIMIT 24
) OR rowid = (
 SELECT max(rowid) FROM runs WHERE report IS NOT NULL AND CAST(snapshots AS TEXT) LIKE '["embedded evaluator %'
) ORDER BY rowid DESC`)
	if err != nil {
		return h, err
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		var checksum string
		if err := rows.Scan(&data, &checksum); err != nil {
			return h, err
		}
		if digest(data) != checksum {
			return h, errors.New("feedback report checksum mismatch")
		}
		var d document
		if err := json.Unmarshal(data, &d); err != nil {
			return h, err
		}
		h.learn(d)
	}
	if previous != nil {
		h.learn(*previous)
	}
	return h, rows.Err()
}

func (h feedback) apply(a assignment) (string, string) {
	key := a.provider + " / " + a.role
	signals := slices.Sorted(maps.Keys(h.signals[key]))
	var prompt string
	for _, s := range signals {
		prompt += "\n" + coaching[s]
	}
	if prompt == "" {
		return "", ""
	}
	return prompt, "feedback · " + key + " · " + strings.Join(signals, ", ")
}

func (r *report) quality() {
	var failed int
	var wasted int64
	for _, a := range r.Attempts {
		if a.Error != "" {
			failed++
			for _, m := range a.Models {
				wasted += m.Total
			}
		}
	}
	r.coverage = append(r.coverage, fmt.Sprintf("failed attempts · %d of %d · %d known tokens", failed, len(r.Attempts), wasted))
}
