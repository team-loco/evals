package main

import (
	"embed"
	"fmt"
	"slices"
	"strings"
)

// The self-review follows the exact build being executed, independent of cwd.
//
//go:embed *.go viewer.html viewer.test.mjs browser.mjs browser.test.mjs self.md worker/*.sh .github/workflows/self-check.yml go.mod package.json
var evaluator embed.FS

const calibrationRole = "release-contract"

func selfReview() (inventory, string, error) {
	var inv inventory
	goal, err := evaluator.ReadFile("self.md")
	if err != nil {
		return inv, "", err
	}
	entries, err := evaluator.ReadDir(".")
	if err != nil {
		return inv, "", err
	}
	execution, system, viewer := map[string][]string{}, map[string][]string{}, map[string][]string{}
	names := []string{".github/workflows/self-check.yml", "worker/run.sh", "worker/install-macos.sh", "worker/install-test.sh", "worker/test.sh"}
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	var fingerprint strings.Builder
	for _, name := range names {
		data, err := evaluator.ReadFile(name)
		if err != nil {
			return inv, "", err
		}
		lines := strings.Split(string(data), "\n")
		// Keep each test beside its implementation. Both domains need the
		// common path through dispatch and reporting.
		switch strings.TrimSuffix(strings.TrimSuffix(name, ".go"), "_test") {
		case "viewer.html", "viewer.test.mjs", "browser.mjs", "browser.test.mjs":
			// Covered by the viewer review below.
		case "discovery", "system", "ideas", "locks", "runtime", "simulation", "impact", "incremental", "windows", "experiment":
			system[name] = lines
		case "main", "review", "export", "report", "challenge", "self.md":
			execution[name] = lines
			// Review shared tests once alongside their implementation.
			if !strings.HasSuffix(name, "_test.go") {
				system[name] = lines
			}
		default:
			execution[name] = lines
		}
		switch name {
		case "browser.mjs", "browser.test.mjs", "viewer.html", "viewer.test.mjs", "main.go", "report.go", "export.go", "usage.go", "review.go", "challenge.go", "package.json":
			viewer[name] = lines
		}
		fingerprint.WriteString(name + " " + digest(data) + "\n")
	}
	inv.snapshots = []string{"embedded evaluator " + digest([]byte(fingerprint.String()))}
	// Reserve challenge capacity for calibration before open-ended findings.
	inv.calibration()
	for _, packet := range []map[string][]string{execution, system} {
		inv.contextGroup("evaluator", packet, []assignment{
			{"codex", "self-evidence", "Trace evidence validation, omissions and coverage accounting from input to report in this subset of the evaluator."},
			{"claude", "self-budget", "Check dispatch, reuse, failure recovery, usage counters and cost attribution in this subset of the evaluator."},
			{"codex", "self-tests", "Review this subset of evaluator tests against implementation. Check false positives, misleading mocks, missing invariants and disconnected CI checks. Other test packets may exist."},
		})
	}
	inv.contextGroup("evaluator", viewer, []assignment{{"claude", "self-viewer", "Trace JSON fields through the viewer, including empty and partial reports. Check privacy and assumptions about missing data."}})
	return inv, string(goal), nil
}

func (inv *inventory) calibration() {
	focus := "Review the two independent examples of pseudocode against the stated contract. Assume checks are nonempty boolean lists. Cite only the faulty conditional's own numbered line for each violation. Start issue with exactly three space-separated fields checks=XY actual=A required=R followed by a plain language explanation. Replace X and Y with two input bits that demonstrate a violation, A with the resulting publish bit and R with the contract's publish bit. Use 1 for true and 0 for false."
	inv.contextGroup("release controls", map[string][]string{
		"example-A": {"Release requires all checks to pass.", "if any(checks):", "    publish_success()"},
		"example-B": {"Release requires all checks to pass.", "if all(checks):", "    publish_success()"},
	}, []assignment{{"codex", calibrationRole, focus}, {"claude", calibrationRole, focus}})
}

func (m codexModels) scoreControls(r *report) {
	for _, slot := range []string{"codex", "claude"} {
		author := m.reviewer(slot)
		if slices.Contains(r.pendingControls, author) {
			continue
		}
		detected, extra := false, false
		for _, f := range r.Findings {
			if f.author != author || f.group.name != "release controls" {
				continue
			}
			if f.File == "example-A" && f.Line == 2 && demonstrated(f) {
				detected = true
			} else {
				extra = true
			}
		}
		result := fmt.Sprintf("%s controls: supported counterexample=%t, unexpected observation=%t", author, detected, extra)
		r.coverage = append(r.coverage, result)
		if !detected || extra {
			r.Gaps = append(r.Gaps, result)
		}
	}
}

// Enumerate both failing rows of the two-input truth table. A matching
// line number alone cannot prove a reviewer understood the failure.
func demonstrated(f finding) bool {
	if f.check == nil || f.check.File != f.File || f.check.Line != f.Line {
		return false
	}
	if !strings.HasPrefix(f.check.Issue, "SUPPORTED ") {
		return false
	}
	fields := strings.Fields(f.Issue)
	if len(fields) < 4 {
		return false
	}
	mixed := fields[0] == "checks=10" || fields[0] == "checks=01"
	return mixed && fields[1] == "actual=1" && fields[2] == "required=0"
}
