package main

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Candidates are review obligations. Only a controlled comparison
// can establish a lock's effect, and static matches can include dead SQL.
var lockClause = regexp.MustCompile(`(?i)\b(for\s+(no\s+key\s+update|update|key\s+share|share)|lock\s+table|pg_(try_)?advisory(_xact)?_lock(_shared)?\s*\()`)
var queryName = regexp.MustCompile(`^\s*--\s*name:\s*([A-Za-z_]\w*)`)
var goCall = regexp.MustCompile(`\.([A-Za-z_]\w*)\s*\(`)

type lockTrial struct {
	Revision          string    `json:"revision,omitempty"`
	Source            string    `json:"source"`
	Digest            string    `json:"digest"`
	Invariant         string    `json:"invariant"`
	Protocol          string    `json:"protocol"`
	WithViolations    *int      `json:"withViolations"`
	WithoutViolations *int      `json:"withoutViolations"`
	Pool              int       `json:"pool"`
	Waiters           int       `json:"waiters"`
	WaitMS            []float64 `json:"lockWaitMS"`
	AcquireMS         []float64 `json:"acquireMS"`
	BaselineMS        []float64 `json:"baselineMS"`
	UnrelatedMS       []float64 `json:"unrelatedMS"`
	RecoveredMS       []float64 `json:"recoveredMS"`
	Timeouts          *int      `json:"timeouts"`
	LimitMS           float64   `json:"limitMS"`
}

func (t lockTrial) summary() (string, error) {
	if t.WithViolations == nil || t.WithoutViolations == nil || t.Timeouts == nil || *t.WithViolations < 0 || *t.WithoutViolations < 0 || *t.Timeouts < 0 {
		return "", fmt.Errorf("missing or invalid lock outcome counts for %s", t.Source)
	}
	if t.Pool < 1 || t.Waiters < 1 || t.LimitMS <= 0 || strings.TrimSpace(t.Invariant) == "" || strings.TrimSpace(t.Protocol) == "" {
		return "", fmt.Errorf("invalid contention protocol for %s", t.Source)
	}
	var p95 []float64
	var sizes []int
	for _, sample := range [][]float64{t.WaitMS, t.AcquireMS, t.BaselineMS, t.UnrelatedMS, t.RecoveredMS} {
		if len(sample) == 0 || slices.Min(sample) < 0 {
			return "", fmt.Errorf("missing or negative timing for %s", t.Source)
		}
		v := slices.Clone(sample)
		slices.Sort(v)
		p95 = append(p95, v[len(v)-1-len(v)/20])
		sizes = append(sizes, len(v))
	}
	return fmt.Sprintf("%s · %s · %s · violations with/without %d/%d · pool %d waiters %d · p95 ms (lock, acquire, baseline, unrelated under load, recovery) %v n=%v · timeouts %d · unrelated budget %g ms exceeded=%t", t.Source, t.Invariant, t.Protocol, *t.WithViolations, *t.WithoutViolations, t.Pool, t.Waiters, p95, sizes, *t.Timeouts, t.LimitMS, p95[3] > t.LimitMS), nil
}

func (inv *inventory) locks(files map[string][]string, trials []lockTrial) error {
	bySource := map[string]lockTrial{}
	for _, trial := range trials {
		if _, ok := bySource[trial.Source]; ok {
			return fmt.Errorf("duplicate lock trial %s", trial.Source)
		}
		bySource[trial.Source] = trial
	}
	callers := map[string][]string{}
	names := slices.Sorted(maps.Keys(files))
	for _, file := range names {
		if path.Ext(file) != ".go" || testPath(file) {
			continue
		}
		for _, match := range goCall.FindAllStringSubmatch(strings.Join(files[file], "\n"), -1) {
			callers[match[1]] = append(callers[match[1]], file)
		}
	}
	for _, file := range names {
		if path.Ext(file) != ".sql" {
			continue
		}
		lines := files[file]
		selected := map[string][]string{file: lines}
		query := ""
		var positions []string
		// Preserve newlines so a split clause belongs to the line where it starts.
		sql := make([]string, len(lines))
		for i, line := range lines {
			sql[i], _, _ = strings.Cut(line, "--")
		}
		matches := lockClause.FindAllStringIndex(strings.Join(sql, "\n"), -1)
		offset := 0
		for n, line := range lines {
			if m := queryName.FindStringSubmatch(line); m != nil {
				query = m[1]
			}
			offset += len(sql[n]) + 1
			if len(matches) == 0 || matches[0][0] >= offset {
				continue
			}
			for len(matches) > 0 && matches[0][0] < offset {
				matches = matches[1:]
			}
			id := fmt.Sprintf("%s:%d", file, n+1)
			positions = append(positions, id)
			for _, caller := range callers[query] {
				selected[caller] = files[caller]
			}
		}
		if len(positions) == 0 {
			continue
		}
		hash, err := scopeDigest(selected)
		if err != nil {
			return err
		}
		var evidence []string
		for _, id := range positions {
			trial, ok := bySource[id]
			state := "unmeasured"
			if ok {
				delete(bySource, id)
				state = "stale"
				root, _, _ := strings.Cut(file, "/")
				sameRevision := trial.Revision == "" || slices.Contains(inv.snapshots, root+" "+trial.Revision)
				if trial.Digest == hash && sameRevision {
					summary, err := trial.summary()
					if err != nil {
						return err
					}
					state = "supplied"
					evidence = append(evidence, summary)
					inv.measurements = append(inv.measurements, summary)
				}
			}
			item := "lock candidate " + id + " · " + state + " · " + hash
			inv.lockRegister = append(inv.lockRegister, item)
			if state != "supplied" {
				inv.gaps = append(inv.gaps, item)
			}
		}
		shared := map[string][]string{file: lines}
		delete(selected, file)
		if len(evidence) > 0 {
			shared["@lock-trials"] = evidence
		}
		inv.paired("transactions "+file, shared, selected, []assignment{
			{"codex", "lock-necessity", "Callers may be split across reviews. For each explicit lock trace the protected invariant, callers, order, lifetime, isolation and what breaks without it. Distinguish correctness from throughput. A zero violation count never proves redundancy. Name missing evidence."},
			{"claude", "lock-availability", "Assess bounded waits, cancellation, pool fairness, unrelated tenant progress, timeouts, deadlocks and recovery. Compare measured controls with contention and state sample limits. Defensive availability review only. Never recommend bypassing integrity or give disruption instructions."},
		})
	}
	if len(bySource) > 0 {
		return fmt.Errorf("unmatched lock trial %q", slices.Sorted(maps.Keys(bySource))[0])
	}
	return nil
}
