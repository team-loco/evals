package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

type experiment struct {
	Name      string    `json:"name"`
	Protocol  string    `json:"protocol"`
	Metric    string    `json:"metric"`
	Max       *float64  `json:"max"`
	Baseline  []float64 `json:"baseline"`
	Candidate []float64 `json:"candidate"`
}

func median(values []float64) (float64, error) {
	if len(values) < 3 {
		return 0, fmt.Errorf("need at least three observations per series")
	}
	v := slices.Clone(values)
	for _, x := range v {
		if x < 0 || math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, fmt.Errorf("invalid observation")
		}
	}
	slices.Sort(v)
	i := len(v) / 2
	if len(v)%2 == 0 {
		return v[i-1] + (v[i]-v[i-1])/2, nil
	}
	return v[i], nil
}

func (inv *inventory) experiments(exps []experiment) error {
	for i, e := range exps {
		if strings.TrimSpace(e.Protocol) == "" || strings.TrimSpace(e.Name) == "" || strings.TrimSpace(e.Metric) == "" || e.Max == nil || *e.Max < 0 {
			return fmt.Errorf("experiment %d needs name, protocol, metric and nonnegative max", i)
		}
		before, err := median(e.Baseline)
		if err != nil {
			return err
		}
		after, err := median(e.Candidate)
		if err != nil {
			return err
		}
		result := fmt.Sprintf("%s: median %s %g -> %g, maximum %g, exceeded=%t (n=%d/%d)", e.Name, e.Metric, before, after, *e.Max, after > *e.Max, len(e.Baseline), len(e.Candidate))
		inv.measurements = append(inv.measurements, result)
		inv.contextGroup(e.Name, map[string][]string{fmt.Sprintf("@experiment/%d", i): {result, e.Protocol, fmt.Sprint(e.Baseline), fmt.Sprint(e.Candidate)}}, []assignment{{"codex", "experiment", "Review these supplied measurements. Check comparability, confounders, tails and thresholds. No extrapolation beyond the protocol or unsupported causal claims."}})
	}
	return nil
}
