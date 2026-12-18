package main

import (
	"encoding/json/v2"
	"fmt"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
)

type decision struct {
	Incumbent   string   `json:"incumbent"`
	Alternative string   `json:"alternative"`
	Requirement string   `json:"requirement"`
	Experiments []string `json:"experiments"`
}

// An omitted selector means full scope. An invalid one must never expand dispatch.
type flowSelector string

func (f *flowSelector) UnmarshalJSON(data []byte) error {
	var name string
	if err := json.Unmarshal(data, &name); err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("reviewFlow needs a nonempty journey name")
	}
	*f = flowSelector(name)
	return nil
}

type systemConfig struct {
	ProductQuestions map[string]string   `json:"productQuestions,omitempty"`
	Brainstorm       bool                `json:"brainstorm,omitempty"`
	StretchQuestion  stretchQuestion     `json:"stretchQuestion,omitzero"`
	StretchGoals     bool                `json:"stretchGoals,omitempty"`
	ReviewFlow       flowSelector        `json:"reviewFlow,omitempty"`
	Decisions        map[string]decision `json:"decisions"`
	DependsOn        map[string][]string `json:"dependsOn"`
	LockTrials       []lockTrial         `json:"lockTrials"`
	Requires         dependencies        `json:"requires"`
	Outages          map[string][]string `json:"outages"`
	Loads            []loadModel         `json:"loads"`
	Flows            map[string][]string `json:"flows"`
	Experiments      []experiment        `json:"experiments"`
}

func readSystem(file string) (systemConfig, error) {
	var config systemConfig
	if file == "" {
		return config, nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return config, err
	}
	// Raw measurement series are summarized before dispatch. Each model context remains bounded.
	if len(data) > 8<<20 || strings.TrimSpace(string(data)) == "null" {
		return config, fmt.Errorf("expected a system object up to 8 MiB")
	}
	return config, json.Unmarshal(data, &config, json.RejectUnknownMembers(true))
}

func specialists(u *unit) []assignment {
	web, db, infra := false, false, false
	for name := range u.sources {
		switch path.Ext(name) {
		case ".ts", ".tsx", ".js", ".jsx", ".vue", ".svelte", ".html", ".css", ".mjs":
			web = true
		case ".sql":
			db = true
		case ".yaml", ".yml", ".tf", ".tpl":
			infra = true
		}
	}
	roles := []assignment{
		{"codex", "isolation", "Defensive design review. Trace tenant, privilege and data boundaries, least privilege, secrets lifecycle and audit evidence. Identify missing guarantees and compensating controls. No attack or exploit instructions."},
		{"claude", "simplicity", "Trace each rule to its owner. Check redundant upstream validation only if all entry paths guarantee it. Challenge wrappers, generated bloat, parallel mechanisms, misleading terminology, and complexity that makes replacement expensive."},
	}
	if web {
		roles = append(roles, assignment{"claude", "web", "Trace a user action through initial JS, lazy imports, rendering, network fan-out, caching and accessibility. Check scope and naming. Separate static estimates from measured latency and bytes."})
	}
	if db {
		roles = append(roles, assignment{"codex", "database", "Trace queries, keys, cardinality, index order, write amplification, locks and retention. Separate invariants from API defaults. Compare 10k, 100k, 1M and 10M entities under explicit assumptions. Require workload evidence before declaring an index redundant."})
	}
	if infra {
		roles = append(roles, assignment{"claude", "operations", "Challenge provider lock-in, supply-chain trust, rollout coupling, credential ownership, correlated failures, failover and restore. Trace which independent capabilities fail together and why. Defensive review only."})
	}
	return roles
}

type module struct {
	files   map[string][]string
	imports map[string][]string
}

func (inv *inventory) system(config systemConfig) error {
	modules := map[string]*module{}
	files := map[string][]string{}
	owners := map[string]string{}
	edges := map[string]map[string]bool{}
	fileOwners := map[string]string{}
	var topology []string
	for _, u := range inv.units {
		if u.coverage || u.roles != nil {
			continue
		}
		u.roles = append(reviewers(u), specialists(u)...)
		root, _, _ := strings.Cut(u.name, " [part ")
		if modules[root] == nil {
			modules[root] = &module{map[string][]string{}, map[string][]string{}}
		}
		m := modules[root]
		for _, name := range slices.Sorted(maps.Keys(u.sources)) {
			if _, ok := files[name]; ok {
				return fmt.Errorf("duplicate source %s", name)
			}
			lines := u.sources[name]
			files[name] = lines
			fileOwners[name] = root
			m.files[name] = lines
			var id string
			switch path.Base(name) {
			case "go.mod":
				for _, line := range lines {
					fields := strings.Fields(line)
					if len(fields) >= 2 && fields[0] == "module" {
						id = "go:" + strings.Trim(fields[1], `"`)
						break
					}
				}
				if id == "" {
					inv.gaps = append(inv.gaps, "cannot identify "+name)
				}
			case "package.json":
				var pkg struct {
					Name         string            `json:"name"`
					Dependencies map[string]string `json:"dependencies"`
					Dev          map[string]string `json:"devDependencies"`
				}
				if err := json.Unmarshal([]byte(strings.Join(lines, "\n")), &pkg); err != nil {
					inv.gaps = append(inv.gaps, "cannot parse "+name)
					continue
				}
				if pkg.Name != "" {
					id = "npm:" + pkg.Name
				}
				for _, deps := range []map[string]string{pkg.Dependencies, pkg.Dev} {
					for dep := range deps {
						m.imports["npm:"+dep] = []string{name}
					}
				}
			default:
				if path.Ext(name) == ".go" {
					f, err := parser.ParseFile(token.NewFileSet(), name, strings.Join(lines, "\n"), parser.ImportsOnly)
					if err != nil {
						inv.gaps = append(inv.gaps, "cannot parse imports in "+name)
						continue
					}
					for _, spec := range f.Imports {
						value, err := strconv.Unquote(spec.Path.Value)
						if err != nil {
							return err
						}
						key := "go:" + value
						m.imports[key] = append(m.imports[key], name)
					}
				}
			}
			if id != "" {
				if prev, ok := owners[id]; ok && prev != root {
					owners[id] = ""
					inv.gaps = append(inv.gaps, "ambiguous module "+id)
				} else {
					owners[id] = root
				}
			}
		}
	}
	for _, root := range slices.Sorted(maps.Keys(modules)) {
		m := modules[root]
		topology = append(topology, fmt.Sprintf("module %s (%d files)", root, len(m.files)))

		for _, imp := range slices.Sorted(maps.Keys(m.imports)) {
			key := imp
			if strings.HasPrefix(imp, "go:") {
				for {
					if _, ok := owners[key]; ok {
						break
					}
					i := strings.LastIndexByte(key, '/')
					if i < 0 {
						break
					}
					key = key[:i]
				}
			}
			dest := owners[key]
			if dest == "" || dest == root {
				continue
			}
			link(edges, root, dest)
			topology = append(topology, fmt.Sprintf("%s -> %s via %s in %s", root, dest, imp, m.imports[imp][0]))
			var producers []string
			for name := range modules[dest].files {
				if strings.HasPrefix(imp, "go:") {
					if path.Dir(name) == path.Join(dest, strings.TrimPrefix(imp, key)) && path.Ext(name) == ".go" && !strings.HasSuffix(name, "_test.go") {
						producers = append(producers, name)
					}
				} else if path.Base(name) == "package.json" {
					producers = append(producers, name)
				}
			}
			if strings.HasPrefix(imp, "npm:") {
				inv.gaps = append(inv.gaps, root+" -> "+dest+" via "+imp+" compares manifests only. Declare a journey for runtime call sites.")
			}
			inv.boundary(root+" -> "+dest+" via "+imp, files, m.imports[imp], producers)
		}
	}
	if err := declaredEdges(config.DependsOn, modules, edges, &topology); err != nil {
		return err
	}
	var focused []*unit
	focus := string(config.ReviewFlow)
	experimental, err := config.experimentalReviews(focus)
	if err != nil {
		return err
	}
	if focus != "" {
		if _, ok := config.Flows[focus]; !ok {
			return fmt.Errorf("unknown reviewFlow %q", focus)
		}
	}
	for flow, question := range config.ProductQuestions {
		if _, ok := config.Flows[flow]; !ok || !validPrompt(question) {
			return fmt.Errorf("productQuestions needs a declared journey and a question of 1 to 1500 bytes for %q", flow)
		}
	}
	for flow := range config.Decisions {
		if _, ok := config.Flows[flow]; !ok {
			return fmt.Errorf("decision requires a matching flow %q", flow)
		}
	}
	for _, flow := range slices.Sorted(maps.Keys(config.Flows)) {
		selected := map[string][]string{}
		if len(config.Flows[flow]) < 2 || strings.TrimSpace(flow) == "" {
			return fmt.Errorf("flow %q needs a name and at least two selectors", flow)
		}
		for _, pattern := range config.Flows[flow] {
			matched := false
			for name, lines := range files {
				ok, err := path.Match(pattern, name)
				if err != nil {
					return err
				}
				if ok {
					selected[name] = lines
					matched = true
				}
			}
			if !matched {
				return fmt.Errorf("flow %s unmatched selector %s", flow, pattern)
			}
		}
		if len(selected) < 2 {
			return fmt.Errorf("flow %s needs distinct endpoints", flow)
		}
		topology = append(topology, "declared journey "+flow+" via "+strings.Join(config.Flows[flow], " -> "))
		start := len(inv.units)
		inv.contextGroup(flow, selected, []assignment{
			{"codex", "journey", "Follow this end-to-end journey: " + flow + ". Compare semantics, scope, naming, defaults, web/CLI decisions and API ownership. Explain where independent implementations can diverge and what moving a decision would cost."},
			{"claude", "resilience", "Trace this journey through partial failures, retries, recovery and growth: " + flow + ". Challenge the need for each component and the cost of swapping it. Distinguish common fate from standalone outages."}})
		if question, ok := config.ProductQuestions[flow]; ok {
			inv.contextGroup("Product behavior · "+flow, selected, []assignment{{"codex", behaviorRole, "Product behavior for " + flow + ". " + question}})
		}
		if d, ok := config.Decisions[flow]; ok {
			if err := inv.decisionReview(flow, selected, d, config.Experiments); err != nil {
				return err
			}
		}
		if flow == focus && len(experimental) > 0 {
			start = len(inv.units)
			inv.contextGroup("Experimental · "+flow, selected, experimental)
		}
		if flow == focus {
			focused = slices.Clone(inv.units[start:])
			if len(focused) == 0 {
				return fmt.Errorf("flow %q cannot fit joint review context", flow)
			}
		}
	}
	if err := inv.locks(files, config.LockTrials); err != nil {
		return err
	}
	if err := inv.simulate(config); err != nil {
		return err
	}
	topology = append(topology, inv.runtime...)
	inv.contextGroup("whole system", map[string][]string{"@topology": topology}, []assignment{
		{"codex", "topology", "Question this system as a whole. Look for cycles, bottlenecks, tight coupling and ownership conflicts across modules. Separate static imports, declared requirements and sampled calls. Only declared requirements establish modeled dependency. Never infer runtime outages or absence from this map alone."},
		{"claude", "alternatives", "Independently challenge architectural assumptions. What could be deleted or made replaceable? Consider operational cost and counterarguments. A static dependency does not prove a runtime dependency."}})
	if err := inv.impact(modules, edges, fileOwners); err != nil {
		return err
	}
	if err := inv.experiments(config.Experiments); err != nil {
		return err
	}
	if focus != "" {
		inv.gaps = append(inv.gaps, fmt.Sprintf("Review limited to flow %q. %d other groups outside dispatch scope.", focus, len(inv.units)-len(focused)))
		inv.units = focused
	}
	return nil
}

func (inv *inventory) contextGroup(name string, files map[string][]string, roles []assignment) {
	size := 0
	for file, lines := range files {
		size += len(file) + len(strings.Join(lines, "\n"))
	}
	if size > maxBytes {
		inv.gaps = append(inv.gaps, name+" exceeds 128 KiB joint context. Narrow the journey.")
		return
	}
	inv.units = append(inv.units, &unit{name: name, sources: files, roles: roles})
}

// Repeat the shared sources in each packet so each reviewer can see
// both the implementation and at least one caller or test.
func (inv *inventory) paired(subject string, core, additional map[string][]string, roles []assignment) {
	cost := func(name string, lines []string) int { return len(name) + len(strings.Join(lines, "\n")) }
	base := 0
	for name, lines := range core {
		base += cost(name, lines)
	}
	packet := maps.Clone(core)
	size := base
	for _, name := range slices.Sorted(maps.Keys(additional)) {
		n := cost(name, additional[name])
		if size+n > maxBytes && size > base {
			inv.contextGroup(subject, packet, roles)
			packet = maps.Clone(core)
			size = base
		}
		packet[name] = additional[name]
		size += n
	}
	inv.contextGroup(subject, packet, roles)
}

func (inv *inventory) decisionReview(flow string, files map[string][]string, d decision, trials []experiment) error {
	current, other := strings.TrimSpace(d.Incumbent), strings.TrimSpace(d.Alternative)
	if current == "" || other == "" || strings.EqualFold(current, other) || strings.TrimSpace(d.Requirement) == "" {
		return fmt.Errorf("decision %q needs two distinct options and a requirement", flow)
	}
	subject := "decision " + flow
	evidence := maps.Clone(files)
	evidence["@decision"] = []string{"Incumbent: " + current, "Alternative: " + other, "Required outcome: " + d.Requirement}
	inv.runtime = append(inv.runtime, subject+" · "+strings.Join(evidence["@decision"], " · "))
	if len(d.Experiments) == 0 {
		inv.gaps = append(inv.gaps, subject+" has no comparative measurements. Static review only.")
	}
	for _, name := range d.Experiments {
		key := "@trial/" + name
		for _, trial := range trials {
			if trial.Name != name {
				continue
			}
			if evidence[key] != nil {
				return fmt.Errorf("%s ambiguous trial %q", subject, name)
			}
			data, err := json.Marshal(trial)
			if err != nil {
				return err
			}
			evidence[key] = []string{"Baseline is incumbent, candidate is alternative. Max applies to candidate median.", string(data)}
		}
		if evidence[key] == nil {
			return fmt.Errorf("%s missing trial %q", subject, name)
		}
	}
	inv.contextGroup(subject, evidence, []assignment{
		{"codex", "incumbent", "Make the strongest case for keeping the current design. Which required guarantees would be lost if it were removed? Trace ownership, state, failure recovery and operational costs through both endpoints. Report only evidenced problems. Treat @decision as assumptions, never proof of behavior."},
		{"claude", "alternative", "Question whether the incumbent is necessary. Compare the alternative and doing without either under the same requirement. Identify coupling, extra failure points and switching costs from both endpoints. Account for contrary evidence and trial limitations. Never assume feature parity or infer performance from source. Report only grounded issues."},
	})
	return nil
}

// Hold the provider, source, constraints and output contract fixed within each pair.
func stretchReviews(flow string) []assignment {
	var roles []assignment
	for _, goal := range []struct{ provider, topic, question, target string }{
		{"codex", "size", "Where does code repeat or implement work the system can avoid? Identify the responsibility, its necessary owner, and the net production lines involved. Count displaced work, dependencies and generated code. Exclude formatting, comments, tests and documentation from savings.", "Aim to eliminate 50% of the production lines for this journey. Question entire layers, even if the target looks impossible."},
		{"claude", "latency", "Where does avoidable work dominate end-to-end p95 latency? Trace the critical path, fan-out and remaining lower bound. Specify workload, concurrency, cold and warm conditions, resource costs and a repeatable comparison.", "Aim to make this journey 100x faster at p95. Question the entire algorithm and data flow, even if the target looks impossible."},
	} {
		roles = append(roles, pairedQuestion(flow, goal.provider, stretchQuestion{goal.topic, goal.question, goal.target})...)
	}
	return roles
}

func pairedQuestion(flow, provider string, q stretchQuestion) []assignment {
	base := "Review the journey " + flow + ". " + q.Question + " Preserve every feature, API contract, error behavior, tenant boundary, durability and recovery guarantee. Report only a source-backed constraint or cost. Describe the smallest counterfactual that explains it, the strongest reason it may be necessary, and a falsifiable parity and measurement test. Label estimates and unknowns. Never claim a target was achieved or invent measurements. Never issue a finding merely because a target is unmet."
	return []assignment{{provider, "control-" + q.Topic, base}, {provider, "stretch-" + q.Topic, base + " " + q.Target}}
}
