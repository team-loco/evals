package main

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Every group must retain at least one member. An empty outer list is a leaf.
type dependencies map[string][][]string

func (g dependencies) validate() error {
	if len(g) > 256 {
		return fmt.Errorf("at most 256 simulation components")
	}
	for name, groups := range g {
		if !serviceName.MatchString(name) || groups == nil {
			return fmt.Errorf("invalid component %q, use [] for a leaf", name)
		}
		for _, group := range groups {
			if len(group) == 0 {
				return fmt.Errorf("empty dependency group on %s", name)
			}
			for _, dep := range group {
				if _, ok := g[dep]; !ok || dep == name {
					return fmt.Errorf("invalid dependency %s -> %s", name, dep)
				}
			}
		}
	}
	return nil
}

func (g dependencies) loss(outage []string) []string {
	down := map[string]bool{}
	for _, s := range outage {
		down[s] = true
	}
	var affected []string
	for {
		before := len(down)
		for name, groups := range g {
			if down[name] {
				continue
			}
			for _, group := range groups {
				if !slices.ContainsFunc(group, func(s string) bool { return !down[s] }) {
					down[name] = true
					affected = append(affected, name)
					break
				}
			}
		}
		if len(down) == before {
			break
		}
	}
	slices.Sort(affected)
	return affected
}

type loadModel struct {
	Metric    string  `json:"metric"`
	Fixed     float64 `json:"fixed"`
	PerEntity float64 `json:"perEntity"`
	Budget    float64 `json:"budget"`
}

func (inv *inventory) simulate(config systemConfig) error {
	graph := config.Requires
	if err := graph.validate(); err != nil {
		return err
	}
	var results []string
	for _, name := range slices.Sorted(maps.Keys(graph)) {
		inv.runtime = append(inv.runtime, fmt.Sprintf("declared %s requires all groups, any member per group: %v", name, graph[name]))
		lost := graph.loss([]string{name})
		results = append(results, fmt.Sprintf("model: loss of %s propagates to %v", name, lost))
	}
	for _, domain := range slices.Sorted(maps.Keys(config.Outages)) {
		down := config.Outages[domain]
		if !serviceName.MatchString(domain) || len(down) == 0 {
			return fmt.Errorf("invalid outage %q", domain)
		}
		for _, s := range down {
			if _, ok := graph[s]; !ok {
				return fmt.Errorf("unknown failed component %s", s)
			}
		}
		results = append(results, fmt.Sprintf("model: %s removes %v and propagates to %v", domain, down, graph.loss(down)))
	}
	for _, load := range config.Loads {
		if strings.TrimSpace(load.Metric) == "" || load.Budget <= 0 || load.PerEntity <= 0 || load.Fixed < 0 {
			return fmt.Errorf("load model needs metric, positive budget, positive perEntity and nonnegative fixed cost")
		}
		for _, n := range []int{10000, 100000, 1000000, 10000000} {
			value := load.Fixed + float64(n)*load.PerEntity
			if math.IsInf(value, 0) {
				return fmt.Errorf("load model overflow")
			}
			results = append(results, fmt.Sprintf("model: %s at %d entities = %g + %d × %g = %s, budget %g, exceeded=%t", load.Metric, n, load.Fixed, n, load.PerEntity, strconv.FormatFloat(value, 'f', -1, 64), load.Budget, value > load.Budget))
		}
	}
	inv.measurements = append(inv.measurements, results...)
	if len(results)+len(inv.runtime) > 0 {
		context := map[string][]string{}
		if len(inv.runtime) > 0 {
			context["@runtime"] = inv.runtime
		}
		if len(results) > 0 {
			context["@simulation"] = results
		}
		inv.contextGroup("operating assumptions", context, []assignment{
			{"codex", "failure-domains", "Trace shared causes of failure across declared groups and observed calls. Question failover independence, cycles and hidden startup dependencies. Distinguish model results from actual incidents."},
			{"claude", "capacity", "Compare declared assumptions with samples. Challenge linear growth, queueing, saturation, tail latency and sampling bias. Quantify limits only where evidence permits. A modeled threshold crossing is not a measurement."},
		})
	}
	return nil
}
