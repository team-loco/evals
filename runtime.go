package main

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Keep only service relationships, timing and error counts. No span names,
// attributes, identifiers or payloads are passed to reviewers.
type span struct {
	TraceID, SpanID, ParentSpanID      string
	StartTimeUnixNano, EndTimeUnixNano string
	Status                             struct{ Code int }
}

type traceExport struct {
	ResourceSpans []struct {
		Resource struct {
			Attributes []struct {
				Key   string
				Value struct{ StringValue string }
			}
		}
		ScopeSpans []struct{ Spans []span }
	}
}

var serviceName = regexp.MustCompile("^[a-zA-Z0-9_./:-]{1,160}$")
var hexID = regexp.MustCompile("^[a-f0-9]+$")

func validID(id string, n int) bool {
	return len(id) == n && hexID.MatchString(id) && strings.Trim(id, "0") != ""
}

func observations(data []byte) ([]string, int, error) {
	var export traceExport
	if err := json.Unmarshal(data, &export, json.MatchCaseInsensitiveNames(true)); err != nil {
		return nil, 0, fmt.Errorf("invalid OTLP JSON")
	}
	type node struct {
		service, parent string
		duration        float64
		failed          bool
	}
	nodes := map[string]node{}
	for _, rs := range export.ResourceSpans {
		service := ""
		for _, a := range rs.Resource.Attributes {
			if a.Key == "service.name" {
				service = a.Value.StringValue
			}
		}
		if !serviceName.MatchString(service) {
			return nil, 0, fmt.Errorf("missing or unsupported service.name")
		}
		for _, scope := range rs.ScopeSpans {
			for _, s := range scope.Spans {
				trace, id, parent := strings.ToLower(s.TraceID), strings.ToLower(s.SpanID), strings.ToLower(s.ParentSpanID)
				if !validID(trace, 32) || !validID(id, 16) {
					return nil, 0, fmt.Errorf("invalid trace or span ID")
				}
				if _, exists := nodes[trace+id]; exists {
					return nil, 0, fmt.Errorf("duplicate span in trace")
				}
				n := node{service: service, duration: -1, failed: s.Status.Code == 2}
				if parent != "" {
					if !validID(parent, 16) || parent == id {
						return nil, 0, fmt.Errorf("invalid parent ID")
					}
					n.parent = trace + parent
				}
				if s.StartTimeUnixNano != "" || s.EndTimeUnixNano != "" {
					start, e1 := strconv.ParseUint(s.StartTimeUnixNano, 10, 64)
					end, e2 := strconv.ParseUint(s.EndTimeUnixNano, 10, 64)
					if e1 != nil || e2 != nil || end < start {
						return nil, 0, fmt.Errorf("invalid span timing")
					}
					n.duration = float64(end-start) / 1e6
				}
				nodes[trace+id] = n
			}
		}
	}
	if len(nodes) == 0 {
		return nil, 0, fmt.Errorf("empty OTLP export")
	}
	type sample struct {
		count, errors int
		timings       []float64
	}
	edges := map[string]*sample{}
	missing := 0
	for _, child := range nodes {
		if child.parent == "" {
			continue
		}
		parent, ok := nodes[child.parent]
		if !ok {
			missing++
			continue
		}
		if parent.service == child.service {
			continue
		}
		key := parent.service + " -> " + child.service
		if edges[key] == nil {
			edges[key] = &sample{}
		}
		e := edges[key]
		e.count++
		if child.failed {
			e.errors++
		}
		if child.duration >= 0 {
			e.timings = append(e.timings, child.duration)
		}
	}
	var lines []string
	for _, key := range slices.Sorted(maps.Keys(edges)) {
		e := edges[key]
		timing := "timing unknown"
		if n := len(e.timings); n > 0 {
			slices.Sort(e.timings)
			timing = fmt.Sprintf("p95 %.2f ms (%d timed)", e.timings[n-1-n/20], n)
		}
		lines = append(lines, fmt.Sprintf("observed %s: %d spans, %d errors, %s", key, e.count, e.errors, timing))
	}
	return lines, missing, nil
}

func (inv *inventory) readTraces(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	const limit = 32 << 20
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return err
	}
	if len(raw) > limit {
		return fmt.Errorf("trace export exceeds 32 MiB")
	}
	lines, missing, err := observations(raw)
	if err != nil {
		return err
	}
	if missing != 0 {
		inv.gaps = append(inv.gaps, fmt.Sprintf("%d spans have missing parents", missing))
	}
	if len(lines) == 0 {
		inv.gaps = append(inv.gaps, "no cross-service span pairs")
	}
	inv.runtime = lines
	return nil
}
