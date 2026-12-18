package main

import (
	"encoding/json/v2"
	"strings"
	"testing"
)

func TestSystemConnections(t *testing.T) {
	a := &unit{name: "client [part 1]", sources: map[string][]string{"client/go.mod": {"module example.com/client"}, "client/main.go": {"package client", `import "example.com/service/pkg"`}, "client/page.tsx": {"const image = deployment.version"}}}
	b := &unit{name: "server [part 1]", sources: map[string][]string{"server/go.mod": {"module example.com/service"}, "server/pkg/model.go": {"package pkg", "type Deployment struct { Version string }"}, "server/schema.sql": {"CREATE INDEX idx ON deployments(image)"}}}
	inv := inventory{units: []*unit{a, b}}
	err := inv.system(systemConfig{Flows: map[string][]string{"naming": {"client/*.tsx", "server/pkg/*.go"}}})
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := (options{refresh: true}).tasks(inv, "")
	if err != nil {
		t.Fatal(err)
	}
	need := map[string]string{"boundary": "example.com/service/pkg", "journey": "deployment.version", "topology": "client -> server via go:example.com/service/pkg", "database": "CREATE INDEX", "web": "deployment.version", "isolation": "package pkg"}
	for _, task := range tasks {
		if val, ok := need[task.role]; ok && strings.Contains(strings.ReplaceAll(task.prompt, `\u003e`, ">"), val) {
			if (task.role == "boundary" || task.role == "journey") && !strings.Contains(task.prompt, "type Deployment") {
				t.Errorf("missing producer for %s", task.role)
			}
			delete(need, task.role)
		}
	}
	if len(need) > 0 {
		t.Fatalf("missing %v", need)
	}
	if err := (&inventory{units: []*unit{a}}).system(systemConfig{Flows: map[string][]string{"missing": {"client/*.tsx", "server/*.go"}}}); err == nil {
		t.Fatal("silently skipped flow endpoint")
	}
}

func TestManifestOnlyBoundary(t *testing.T) {
	inv := inventory{units: []*unit{
		{name: "web", sources: map[string][]string{"web/package.json": {`{"name":"client","dependencies":{"@local/common":"workspace:*"}}`}}},
		{name: "lib", sources: map[string][]string{"lib/package.json": {`{"name":"@local/common"}`}}},
	}}
	if err := inv.system(systemConfig{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(inv.gaps, " "), "manifests only") {
		t.Fatal("declaration mistaken for complete review")
	}
	for _, u := range inv.units {
		if u.roles[0].role == "boundary" && u.sources["web/package.json"] != nil && u.sources["lib/package.json"] != nil {
			return
		}
	}
	t.Fatal("missing npm comparison")
}

func TestTransitiveInvalidation(t *testing.T) {
	keys := func(version string) map[string]string {
		var inv inventory
		for _, root := range []string{"core", "fleet", "client", "other"} {
			text := "fixed"
			if root == "core" {
				text = version
			}
			inv.units = append(inv.units, &unit{name: root, sources: map[string][]string{root + "/rules.md": {text}}})
		}
		config := systemConfig{DependsOn: map[string][]string{"fleet": {"core"}, "client": {"fleet"}, "core": {"fleet"}}}
		if err := inv.system(config); err != nil {
			t.Fatal(err)
		}
		tasks, err := (options{refresh: true}).tasks(inv, "")
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, task := range tasks {
			if task.role == "architecture" {
				out[task.unit.name] = task.key
			}
		}
		return out
	}
	before, after := keys("A"), keys("B")
	if len(before) != 4 || len(after) != 4 {
		t.Fatal("incomplete plan")
	}
	for _, root := range []string{"core", "fleet", "client", "other"} {
		if (before[root] == after[root]) != (root == "other") {
			t.Fatalf("incorrect reuse %s", root)
		}
	}
}

func TestDecisionEvidence(t *testing.T) {
	d := decision{Incumbent: "managed queue", Alternative: "direct dispatch", Requirement: "durable receipt", Experiments: []string{"receipt"}}
	config := systemConfig{Flows: map[string][]string{"publish": {"api.txt", "worker.txt"}}, Decisions: map[string]decision{"publish": d}}
	inventoryForFlow := func() inventory {
		return inventory{units: []*unit{{name: "app", sources: map[string][]string{"api.txt": {"enqueue()"}, "worker.txt": {"ack()"}}}}}
	}
	inv := inventoryForFlow()
	if inv.system(config) == nil {
		t.Fatal("accepted missing trial")
	}
	limit := 5.
	config.Experiments = []experiment{{Name: "receipt", Protocol: "same payload", Metric: "ms", Max: &limit, Baseline: []float64{10, 11, 12}, Candidate: []float64{1, 2, 3}}, {Name: "billing", Protocol: "outside scope", Metric: "ms", Max: &limit, Baseline: []float64{1, 2, 3}, Candidate: []float64{1, 2, 3}}}
	keys := func() map[string]string {
		t.Helper()
		inv := inventoryForFlow()
		if err := inv.system(config); err != nil {
			t.Fatal(err)
		}
		tasks, err := (options{refresh: true}).tasks(inv, "")
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, task := range tasks {
			if task.role == "journey" {
				out["journey"] = task.key
			}
			if task.unit.name != "decision publish" {
				continue
			}
			out[task.provider] = task.key
			for _, s := range []string{"durable receipt", "enqueue()", "ack()", "same payload", "[10,11,12]", "[1,2,3]"} {
				if !strings.Contains(task.prompt, s) {
					t.Errorf("%s missing %s", task.role, s)
				}
			}
			if strings.Contains(task.prompt, "outside scope") {
				t.Error("unrelated trial included")
			}
		}
		return out
	}
	old := keys()
	limit = 1
	now := keys()
	if len(old) != 3 || len(now) != 3 || old["codex"] == now["codex"] || old["claude"] == now["claude"] || old["journey"] != now["journey"] {
		t.Fatal("threshold change must invalidate both decision reviewers only", old, now)
	}
	d.Experiments = nil
	config.Decisions["publish"] = d
	inv = inventoryForFlow()
	if err := inv.system(config); err != nil || len(inv.gaps) != 1 {
		t.Fatal("unmeasured comparison not flagged", err, inv.gaps)
	}
}

func TestFocusedJourney(t *testing.T) {
	config := systemConfig{
		ReviewFlow: "publish",
		Flows:      map[string][]string{"publish": {"producer/release.md", "consumer/display.md"}, "other": {"producer/release.md", "other/note.md"}},
		DependsOn:  map[string][]string{"consumer": {"producer"}},
		Decisions:  map[string]decision{"publish": {Incumbent: "immediate", Alternative: "queued", Requirement: "durable"}},
	}
	plan := func(extra string, scope flowSelector) map[string]string {
		t.Helper()
		inv := inventory{units: []*unit{
			{name: "producer", sources: map[string][]string{"producer/release.md": {"release contract"}, "producer/flags.md": {extra}}},
			{name: "consumer", sources: map[string][]string{"consumer/display.md": {"display ready"}}},
			{name: "other", sources: map[string][]string{"other/note.md": {"unrelated"}}},
		}}
		config.ReviewFlow = scope
		err := inv.system(config)
		if scope == "missing" {
			if err == nil {
				t.Fatal("unknown focus accepted")
			}
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		tasks, err := (options{refresh: true}).tasks(inv, "")
		if err != nil {
			t.Fatal(err)
		}
		if scope != "" && (len(tasks) != 4 || !strings.Contains(strings.Join(inv.gaps, " "), "outside dispatch scope")) {
			t.Fatal("scope hidden or wrong dispatch", len(tasks), inv.gaps)
		}
		keys := map[string]string{}
		for _, task := range tasks {
			if scope != "" && (strings.Contains(task.prompt, "other/note.md") || !strings.Contains(task.prompt, "display ready") || !strings.Contains(task.prompt, "release contract")) {
				t.Fatal("wrong endpoint selection", task.role)
			}
			if task.unit.name == "publish" || task.unit.name == "decision publish" {
				keys[task.role] = task.key
			}
		}
		return keys
	}
	first := plan("v1", "publish")
	full := plan("v1", "")
	changed := plan("v2", "publish")
	if len(first) != 4 {
		t.Fatal("missing journey or comparison reviewers")
	}
	for role, key := range first {
		if full[role] != key || changed[role] == key {
			t.Errorf("unexpected reuse for %s", role)
		}
	}
	plan("v2", "missing")
}

func TestInvalidScopeCannotDispatchEverything(t *testing.T) {
	for _, value := range []string{"null", `""`, `" "`} {
		var c systemConfig
		if json.Unmarshal([]byte(`{"reviewFlow":`+value+`}`), &c) == nil {
			t.Error("invalid focus accepted", value)
		}
	}
}

func TestStretchGoals(t *testing.T) {
	var c systemConfig
	if err := json.Unmarshal([]byte(`{"stretchGoals":true,"flows":{"publish":["api.txt","worker.txt"],"other":["private.txt","api.txt"]}}`), &c, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	build := func() inventory {
		return inventory{units: []*unit{{name: "app", sources: map[string][]string{"api.txt": {"enqueue()"}, "worker.txt": {"ack()"}, "private.txt": {"unrelated"}}}}}
	}
	inv := build()
	if inv.system(c) == nil {
		t.Fatal("unbounded stretch run accepted")
	}
	c.ReviewFlow = "publish"
	plan := func() map[string]task {
		t.Helper()
		inv := build()
		if err := inv.system(c); err != nil {
			t.Fatal(err)
		}
		tasks, err := (options{refresh: true}).tasks(inv, "")
		if err != nil {
			t.Fatal(err)
		}
		byRole := map[string]task{}
		for _, a := range tasks {
			if strings.Contains(a.prompt, "unrelated") || !strings.Contains(a.prompt, "enqueue()") || !strings.Contains(a.prompt, "ack()") {
				t.Fatal("wrong journey", a.role)
			}
			if _, ok := byRole[a.role]; ok {
				t.Fatal("duplicate role", a.role)
			}
			byRole[a.role] = a
		}
		return byRole
	}
	tasks := plan()
	if len(tasks) != 4 {
		t.Fatal("unexpected experiment size", len(tasks))
	}
	for topic, target := range map[string]string{"size": "50%", "latency": "100x"} {
		control, stretch := tasks["control-"+topic], tasks["stretch-"+topic]
		if control.provider == "" || control.provider != stretch.provider || control.key == stretch.key {
			t.Fatal("missing independent comparison", topic)
		}
		base, left, _ := strings.Cut(control.prompt, "\nSources:\n")
		goal, right, _ := strings.Cut(stretch.prompt, "\nSources:\n")
		if left == "" || left != right || strings.Contains(base, "50%") || strings.Contains(base, "100x") || !strings.Contains(goal, target) {
			t.Fatal("confounded comparison", topic)
		}
		for _, prompt := range []string{base, goal} {
			if !strings.Contains(prompt, "Preserve every feature") {
				t.Fatal("feature parity requirement missing", topic)
			}
		}
	}
	c.StretchGoals = false
	ordinary := plan()
	if len(ordinary) != 2 || ordinary["journey"].provider == "" || ordinary["resilience"].provider == "" {
		t.Fatal("experiment leaked into ordinary run")
	}
}
