package main

import (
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
