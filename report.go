package main

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"
)

type finding struct {
	Behavior         *behavior       `json:"behavior,omitempty"`
	Proposal         stretchQuestion `json:"proposal,omitzero"`
	OriginalSeverity string          `json:"originalSeverity,omitempty"`
	EvidenceGroup    string          `json:"evidenceGroup,omitempty"`
	provider, author string
	group            *unit
	check            *finding
	challengeFailed  bool
	Severity         string `json:"severity"`
	File             string `json:"file"`
	Line             int    `json:"line"`
	Quote            string `json:"quote"`
	Issue            string `json:"issue"`
}

func (f finding) description() string {
	if f.Proposal.Topic == "" {
		return f.Issue
	}
	return f.Issue + " Proposed experiment · " + f.Proposal.Question + " " + f.Proposal.Target
}

type review struct {
	Findings []finding `json:"findings"`
}

type report struct {
	pendingControls  []string
	store            *ledger
	coverage         []string
	reused, units    int
	excluded         []string
	snapshots, links []string
	Attempts         []attempt
	Findings         []finding
	Gaps             []string
}

func (r report) print(out io.Writer, rates map[string]rate) error {
	var b strings.Builder
	fmt.Fprintln(&b, "# Evaluation")
	fmt.Fprintf(&b, "\n%d input groups · %d excluded paths · %d reused reviews.\n", r.units, len(r.excluded), r.reused)
	fmt.Fprintln(&b, "\nAgent claims require review. Citations establish a text match only. Excluded paths and cross-group behavior are outside verified coverage.")
	for _, rev := range r.snapshots {
		fmt.Fprintln(&b, "\nSnapshot", plain(rev))
	}
	if len(r.excluded) > 0 {
		fmt.Fprintln(&b, "\n### Excluded from review")
		for _, name := range r.excluded {
			fmt.Fprintln(&b, "-", plain(name))
		}
	}
	if len(r.links) > 0 {
		fmt.Fprintln(&b, "\nPublic metadata and release excerpts provide context. Claims about adoption, migration costs or tradeoffs have not been independently verified.")
	}
	for _, link := range r.links {
		fmt.Fprintln(&b, "\nResearch source", link)
	}
	if len(r.Gaps) > 0 {
		fmt.Fprintln(&b, "\n**Partial review**")
		for _, g := range r.Gaps {
			fmt.Fprintf(&b, "\n- %s", g)
		}
		fmt.Fprintln(&b)
	}
	if len(r.Findings) == 0 {
		fmt.Fprintln(&b, "\nNo evidence-linked issues returned. This does not prove absence of defects.")
	}
	sort.SliceStable(r.Findings, func(i, j int) bool { return r.Findings[i].Severity < r.Findings[j].Severity })
	for _, f := range r.Findings {
		if f.EvidenceGroup != "" {
			fmt.Fprintln(&b, "\n", f.EvidenceGroup)
		}
		fmt.Fprintf(&b, "\n## %s · %s:%d · %s\n\n%s\n", f.Severity, plain(f.File), f.Line, f.provider, plain(f.description()))
		if a := f.Behavior; a != nil {
			fmt.Fprintf(&b, "\n### %s\n\n**User expectation** %s\n\n**What goes wrong** %s\n\n**Tradeoff** %s\n\n**Decision** %s\n", plain(f.group.name), plain(a.Promise), plain(a.Counterexample), plain(a.Tradeoff), plain(a.Decision))
		}
		if v := f.check; v != nil {
			fmt.Fprintf(&b, "\nChallenge · %s · %s:%d · %s\n", v.provider, plain(v.File), v.Line, plain(v.Issue))
		}
	}
	fmt.Fprintln(&b, "\n## Usage\n\n| Provider | Agent | Attempt | Model | Fresh input | Cache read | Cache write | Output | Tokens | Estimated USD |\n|---|---|---:|---|---:|---:|---:|---:|---:|---:|")
	sum := r.usage(rates)
	for _, a := range r.Attempts {
		role := a.Role
		if a.Error != "" {
			role += " (failed)"
		}
		if len(a.Models) == 0 {
			fmt.Fprintf(&b, "| %s | %s | %d | unknown | — | — | — | — | — | — |\n", a.Provider, role, a.Number)
		}
		for _, model := range slices.Sorted(maps.Keys(a.Models)) {
			t := a.Models[model]
			price := "—"
			if rate, ok := rates[model]; ok {
				amount := rate.estimate(t)
				price = fmt.Sprintf("%.6f", amount)
			}
			fmt.Fprintf(&b, "| %s | %s | %d | %s | %d | %d | %d | %d | %d | %s |\n", a.Provider, role, a.Number, plain(model), t.Input, t.Read, t.Write, t.Output, t.Total, price)
		}
	}
	fmt.Fprintf(&b, "\n**%d known tokens** across %d attempts. %d attempts missing token data.\n", sum.Tokens, len(r.Attempts), sum.Unknown)
	for _, a := range r.Attempts {
		if a.USD != nil {
			fmt.Fprintf(&b, "\n- %s %s attempt %d reported $%.6f", a.Provider, a.Role, a.Number, *a.USD)
		}
	}
	if sum.Priced > 0 {
		fmt.Fprintf(&b, "\n\nProvider-reported subtotal $%.6f (%d/%d attempts).\n", sum.Reported, sum.Priced, len(r.Attempts))
	} else {
		if len(r.Attempts) == 0 {
			fmt.Fprintln(&b, "\nNo new provider calls or usage charges.")
		} else {
			fmt.Fprintln(&b, "\nProvider cost unknown.")
		}
	}
	if sum.EstimatedRows > 0 {
		fmt.Fprintf(&b, "\nRate-card subtotal $%.6f (%d/%d known model rows).\n", sum.Estimate, sum.EstimatedRows, sum.Rows)
	} else if rates != nil {
		fmt.Fprintf(&b, "\nRate-card cost unknown (0/%d known model rows).\n", sum.Rows)
	}
	fmt.Fprintln(&b, "\nThese figures overlap. Do not add them. Actual subscription or invoice charges are unknown.")
	_, err := io.WriteString(out, b.String())
	return err
}

// Findings are untrusted text. Never embed model-supplied links, HTML or images.
func plain(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '<', '>', '[', ']', '|', '\\', '`', '*', '_', '!', '#', '~':
			b.WriteByte('\\')
		case '\n', '\r', '\t':
			r = ' '
		}
		b.WriteRune(r)
	}
	return b.String()
}
