package main

import (
	"encoding/json/v2"
	"strings"
	"testing"
)

func TestProductBehavior(t *testing.T) {
	plan := func(question string) ([]task, error) {
		var cfg systemConfig
		if err := json.Unmarshal([]byte(`{"flows":{"copy":["docs","query"],"billing":["price","docs"]},"reviewFlow":"copy","productQuestions":`+question+`}`), &cfg, json.RejectUnknownMembers(true)); err != nil {
			return nil, err
		}
		inv := inventory{units: []*unit{{name: "app", sources: map[string][]string{"docs": {"use saved settings"}, "query": {"read(history)"}, "price": {"unrelated input"}}}}}
		if err := inv.system(cfg); err != nil {
			return nil, err
		}
		return (options{refresh: true}).tasks(inv, "")
	}
	tasks, err := plan(`{"copy":"Should a copy depend on a rollout?","billing":"Who pays?"}`)
	if err != nil {
		t.Fatal(err)
	}
	var product task
	for _, a := range tasks {
		if strings.Contains(a.prompt, "unrelated input") || strings.Contains(a.prompt, "Who pays?") {
			t.Fatal("scope leak")
		}
		if a.role == "product-behavior" {
			product = a
		}
	}
	if product.unit == nil || !strings.Contains(product.prompt, "Should a copy depend on a rollout?") || !strings.Contains(product.prompt, "use saved settings") || !strings.Contains(product.prompt, "read(history)") {
		t.Fatal("missing context")
	}
	const claim = `{"severity":"P2","file":"query","line":1,"quote":"read(history)","issue":"The copy cannot deploy."`
	const analysis = `,"behavior":{"promise":"Settings survive a copy.","counterexample":"The copy has no rollout.","tradeoff":"Saved settings may be drafts.","decision":"Require explicit publication."}`
	check := func(a task, extra string) ([]finding, error) {
		return a.unit.validate(`{"findings":[` + claim + extra + `}]}`)
	}
	if _, err := check(product, ""); err == nil {
		t.Fatal("accepted shallow review")
	}
	if _, err := check(product, strings.Replace(analysis, "Saved settings may be drafts.", " ", 1)); err == nil {
		t.Fatal("missing tradeoff")
	}
	for _, a := range tasks {
		if a.role != "product-behavior" {
			if _, err := check(a, analysis); err == nil {
				t.Fatal("ordinary claim could masquerade as product review")
			}
		}
	}
	fs, err := check(product, analysis)
	if err != nil {
		t.Fatal(err)
	}
	fs[0].group = product.unit
	doc := (report{Findings: fs}).document(inventory{}, nil)
	data, err := json.Marshal(doc)
	if err != nil || !strings.Contains(string(data), "Require explicit publication.") {
		t.Fatal("lost decision", err)
	}
	for _, bad := range []string{`{"unknown":"What happens?"}`, `{"copy":" "}`} {
		if _, err := plan(bad); err == nil {
			t.Fatal("ignored invalid contract", bad)
		}
	}
}
