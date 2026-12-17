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
	need := map[string]string{"boundary": "example.com/service/pkg", "journey": "deployment.version", "topology": "client", "database": "CREATE INDEX", "web": "deployment.version", "isolation": "package pkg"}
	for _, task := range tasks {
		if val, ok := need[task.role]; ok && strings.Contains(task.prompt, val) {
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
