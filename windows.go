package main

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// Keep the complete text for discovery, policy and change detection. Only
// split when preparing input. A fragment still cites its original path and line.
type fragment struct {
	name    string
	lines   []string
	offset  int
	partial bool
	size    int
}

func fragments(name string, lines []string, budget int) []fragment {
	text := strings.Join(lines, "\n")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if len(text) <= budget {
		return []fragment{{name: name, lines: lines, size: len(text)}}
	}
	var out []fragment
	offset := 0
	for len(text) > budget {
		end := strings.LastIndexByte(text[:budget+1], '\n')
		next := end + 1
		if end < 0 {
			end = budget
			for !utf8.RuneStart(text[end]) {
				end--
			}
			next = end
		}
		if strings.TrimSpace(text[:end]) != "" {
			out = append(out, fragment{name, strings.Split(text[:end], "\n"), offset, true, end})
		}
		offset += strings.Count(text[:next], "\n")
		text = text[next:]
	}
	if strings.TrimSpace(text) != "" {
		out = append(out, fragment{name, strings.Split(text, "\n"), offset, true, len(text)})
	}
	return out
}

func (inv *inventory) splitSources() {
	var expanded []*unit
	for _, u := range inv.units {
		if u.size <= maxBytes {
			expanded = append(expanded, u)
			continue
		}
		// Discovery puts a source larger than the normal group limit in its own group.
		for _, file := range sortedPaths(u) {
			parts := fragments(file, u.sources[file], maxBytes)
			inv.gaps = append(inv.gaps, fmt.Sprintf("%s split into %d excerpts. Cross-excerpt behavior remains unverified.", file, len(parts)))
			for i, part := range parts {
				piece := *u
				piece.name = fmt.Sprintf("%s excerpt %d/%d", u.name, i+1, len(parts))
				piece.sources = map[string][]string{file: part.lines}
				piece.offsets = map[string]int{file: part.offset}
				piece.size = part.size
				piece.excerpt = i + 1
				expanded = append(expanded, &piece)
			}
		}
	}
	inv.units = expanded
}

// Keep both sides in each prompt, even when one implementation spans many
// packets. Never overwrite two excerpts of the same file in a single packet.
func (inv *inventory) boundary(name string, files map[string][]string, consumers, producers []string) {
	if len(producers) == 0 {
		inv.gaps = append(inv.gaps, name+" has no included implementation")
		return
	}
	var sides [2][]fragment
	for i, names := range [][]string{consumers, producers} {
		slices.Sort(names)
		for _, file := range slices.Compact(names) {
			budget := maxBytes/2 - len(file)
			if budget < utf8.UTFMax {
				inv.gaps = append(inv.gaps, name+" has a path too long to pair")
				return
			}
			sides[i] = append(sides[i], fragments(file, files[file], budget)...)
		}
	}
	for _, side := range sides {
		if len(side) == 0 {
			inv.gaps = append(inv.gaps, name+" has no nonblank context to pair")
			return
		}
		slices.SortStableFunc(side, func(a, b fragment) int { return a.size + len(a.name) - b.size - len(b.name) })
	}
	left, right := sides[0], sides[1]
	for part := 1; len(left)+len(right) > 0; part++ {
		packet := &unit{name: fmt.Sprintf("%s #%d", name, part), sources: map[string][]string{}, offsets: map[string]int{}, roles: []assignment{{"claude", "boundary", "Trace the producer and consumer together. Check contract ownership, duplicated work, inconsistent defaults, error propagation, independent deployment and failure coupling. Treat this as partial package context. Package names do not establish runtime traffic."}}}
		add := func(f fragment) {
			packet.sources[f.name] = f.lines
			packet.offsets[f.name] = f.offset
			if f.partial {
				packet.excerpt = part
			}
			packet.size += len(f.name) + f.size
		}
		take := func(side []fragment, fallback fragment) []fragment {
			if len(side) == 0 {
				add(fallback)
				return nil
			}
			add(side[0])
			return side[1:]
		}
		left = take(left, sides[0][0])
		right = take(right, sides[1][0])
		fill := func(side []fragment) []fragment {
			for len(side) > 0 {
				f := side[0]
				if _, ok := packet.sources[f.name]; ok || packet.size+len(f.name)+f.size > maxBytes {
					break
				}
				add(f)
				side = side[1:]
			}
			return side
		}
		left = fill(left)
		right = fill(right)
		if part == 2 {
			inv.gaps = append(inv.gaps, name+" split across reviews. Some caller and implementation pairs remain unverified.")
		}
		inv.units = append(inv.units, packet)
	}
}
