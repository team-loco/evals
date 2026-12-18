package main

import (
	"fmt"
	"maps"
	"slices"
)

// Key each consumer on its reachable producer inputs. Cycles are legitimate
// in a deployed system, so visit each module once per root.
func (inv *inventory) impact(modules map[string]*module, edges map[string]map[string]bool, owners map[string]string) error {
	hashes := map[string]string{}
	for name, m := range modules {
		h, err := scopeDigest(m.files)
		if err != nil {
			return err
		}
		hashes[name] = h
	}
	reach := map[string]map[string]string{}
	for root := range modules {
		seen := map[string]string{}
		queue := []string{root}
		for len(queue) > 0 {
			next := queue[0]
			queue = queue[1:]
			if _, ok := seen[next]; ok {
				continue
			}
			seen[next] = hashes[next]
			for to := range edges[next] {
				queue = append(queue, to)
			}
		}
		delete(seen, root)
		reach[root] = seen
	}
	for _, u := range inv.units {
		upstream := map[string]string{}
		for name := range u.sources {
			maps.Copy(upstream, reach[owners[name]])
		}
		if len(upstream) > 0 {
			h, err := scopeDigest(upstream)
			if err != nil {
				return err
			}
			u.upstream = h
		}
	}
	return nil
}

func link(edges map[string]map[string]bool, from, to string) {
	if edges[from] == nil {
		edges[from] = map[string]bool{}
	}
	edges[from][to] = true
}

func declaredEdges(bindings map[string][]string, modules map[string]*module, edges map[string]map[string]bool, topology *[]string) error {
	for _, from := range slices.Sorted(maps.Keys(bindings)) {
		for _, to := range bindings[from] {
			if modules[from] == nil || modules[to] == nil || from == to {
				return fmt.Errorf("unknown or recursive module binding %s -> %s", from, to)
			}
			link(edges, from, to)
			*topology = append(*topology, fmt.Sprintf("declared module dependency %s -> %s", from, to))
		}
	}
	return nil
}
