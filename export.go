package main

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type observation struct {
	finding
	Reviewer string `json:"reviewer"`
}

type entry struct {
	observation
	Group           string       `json:"group"`
	ChallengeFailed bool         `json:"challengeFailed,omitempty"`
	Challenge       *observation `json:"challenge,omitempty"`
	Anchor          string       `json:"anchor"`
	Comparison      string       `json:"comparison,omitempty"`
}

type totals struct {
	Tokens        int64   `json:"tokens"`
	Unknown       int     `json:"unknown"`
	Reported      float64 `json:"reportedUSD"`
	Priced        int     `json:"reportedAttempts"`
	Estimate      float64 `json:"estimatedUSD"`
	EstimatedRows int     `json:"estimatedRows"`
	Rows          int     `json:"modelRows"`
}

type document struct {
	Controls    []assessment `json:"controls,omitempty"`
	RunID       string       `json:"runId,omitempty"`
	Coverage    []string     `json:"coverage"`
	Version     int          `json:"version"`
	Created     string       `json:"created"`
	Partial     bool         `json:"partial"`
	Snapshots   []string     `json:"snapshots"`
	Groups      int          `json:"groups"`
	Excluded    []string     `json:"excluded"`
	Gaps        []string     `json:"gaps"`
	References  []string     `json:"references"`
	Topology    []string     `json:"topology"`
	Experiments []string     `json:"experiments"`
	Reused      int          `json:"reused"`
	Findings    []entry      `json:"findings"`
	Attempts    []attempt    `json:"attempts"`
	Usage       totals       `json:"usage"`
	Baseline    string       `json:"baseline,omitempty"`
	Unobserved  []string     `json:"unobserved"`
}

func (r report) document(inv inventory, rates map[string]rate) document {
	d := document{Controls: inv.controls, Coverage: r.coverage, Version: 1, Created: time.Now().UTC().Format(time.RFC3339Nano), Partial: len(r.Gaps) > 0, Snapshots: r.snapshots, Groups: r.units, Excluded: r.excluded, Gaps: r.Gaps, References: r.links, Experiments: inv.measurements, Reused: r.reused, Attempts: r.Attempts}
	for _, u := range inv.units {
		if t, ok := u.sources["@topology"]; ok && u.name == "whole system" {
			d.Topology = t
		}
	}
	for _, f := range r.Findings {
		anchor := digest([]byte(strings.Join([]string{f.File, strings.TrimSpace(f.Quote), strings.TrimSuffix(f.provider, " (reused)")}, "\x00")))
		e := entry{observation: observation{f, f.provider}, Group: f.group.name, Anchor: anchor, ChallengeFailed: f.challengeFailed}
		e.Issue = f.description()
		if v := f.check; v != nil {
			e.Challenge = &observation{*v, v.provider}
		}
		d.Findings = append(d.Findings, e)
	}
	slices.SortStableFunc(d.Findings, func(a, b entry) int { return strings.Compare(a.Severity, b.Severity) })
	d.Usage = r.usage(rates)
	return d
}

func (r report) usage(rates map[string]rate) totals {
	var sum totals
	for _, a := range r.Attempts {
		if a.USD != nil {
			sum.Reported += *a.USD
			sum.Priced++
		}
		if len(a.Models) == 0 {
			sum.Unknown++
		}
		for _, model := range slices.Sorted(maps.Keys(a.Models)) {
			count := a.Models[model]
			sum.Tokens += count.Total
			sum.Rows++
			if rate, ok := rates[model]; ok {
				sum.Estimate += rate.estimate(count)
				sum.EstimatedRows++
			}
		}
	}
	return sum
}

func (d *document) compare(previous document) {
	d.Baseline = previous.Created
	old := map[string][]entry{}
	for _, f := range previous.Findings {
		old[f.Anchor] = append(old[f.Anchor], f)
	}
	for i, f := range d.Findings {
		matches := old[f.Anchor]
		if len(matches) == 0 {
			d.Findings[i].Comparison = "New anchor"
			continue
		}
		d.Findings[i].Comparison = "Seen before"
		old[f.Anchor] = matches[1:]
	}
	for _, key := range slices.Sorted(maps.Keys(old)) {
		for _, f := range old[key] {
			d.Unobserved = append(d.Unobserved, fmt.Sprintf("%s:%d %s", f.File, f.Line, f.Issue))
		}
	}
}

func readBaseline(name string) (document, error) {
	var d document
	data, err := os.ReadFile(name)
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal(data, &d); err != nil {
		return d, err
	}
	if d.Version != 1 || d.Created == "" {
		return d, fmt.Errorf("invalid baseline report")
	}
	return d, nil
}

func (r report) export(inv inventory, rates map[string]rate, name string, previous *document) error {
	d := r.document(inv, rates)
	if r.store != nil {
		d.RunID = r.store.run
	}
	if previous != nil {
		d.compare(*previous)
	}
	if name == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		name = filepath.Join(dir, "team-loco", "evals", "reports", strings.ReplaceAll(d.Created, ":", "-")+".json")
	}
	data, err := json.Marshal(d, json.Deterministic(true))
	if err != nil {
		return err
	}
	if r.store != nil {
		if err := r.store.finish(data, d.Partial); err != nil {
			return err
		}
	}
	return writeReport(name, data)
}
func writeReport(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr, os.Remove(name))
	}
	fmt.Fprintln(os.Stderr, "JSON report:", name)
	return nil
}
