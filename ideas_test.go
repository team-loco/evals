package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"strings"
	"testing"
)

func TestBrainstormThenSelect(t *testing.T) {
	plan := func(raw string) ([]task, error) {
		var config systemConfig
		if err := json.Unmarshal([]byte(raw), &config, json.RejectUnknownMembers(true)); err != nil {
			return nil, err
		}
		inv := inventory{units: []*unit{{name: "app", sources: map[string][]string{"a": {"read(queue)"}, "b": {"ack(queue)"}, "c": {"private"}}}}}
		if err := inv.system(config); err != nil {
			return nil, err
		}
		return (options{refresh: true}).tasks(inv, "")
	}
	const scope = `"flows":{"jobs":["a","b"]},"reviewFlow":"jobs"`
	tasks, err := plan(`{` + scope + `,"brainstorm":true}`)
	if err != nil || len(tasks) != 2 {
		t.Fatal(err, len(tasks))
	}
	const proposal = `{"topic":"queue","question":"What determines queue depth?","target":"Keep the queue empty at peak."}`
	const observation = `{"issue":"Pending work grows","file":"a","line":1,"quote":"read(queue)","severity":"P2"}`
	if tasks[0].provider == tasks[1].provider {
		t.Fatal("brainstorm lacks independent providers")
	}
	var exported struct {
		Proposal jsontext.Value `json:"proposal"`
	}
	checkScope := func(a task) {
		t.Helper()
		if strings.Contains(a.prompt, "private") || !strings.Contains(a.prompt, "read(queue)") || !strings.Contains(a.prompt, "ack(queue)") {
			t.Fatal("wrong scope")
		}
	}
	for _, a := range tasks {
		checkScope(a)
		if !strings.Contains(a.prompt, `"proposal"`) {
			t.Fatal("missing proposal instructions")
		}
		if _, err := a.unit.validate(`{"findings":[` + observation + `]}`); err == nil {
			t.Fatal("accepted missing question")
		}
		fs, err := a.unit.validate(`{"findings":[` + strings.TrimSuffix(observation, "}") + `,"proposal":` + proposal + `}]}`)
		if err != nil {
			t.Fatal(err)
		}
		fs[0].group = a.unit
		d := (report{Findings: fs}).document(inventory{}, nil)
		b, err := json.Marshal(d.Findings[0])
		if err != nil || json.Unmarshal(b, &exported) != nil {
			t.Fatal("proposal lost", err)
		}
	}
	tasks, err = plan(`{` + scope + `,"stretchQuestion":` + string(exported.Proposal) + `}`)
	if err != nil || len(tasks) != 4 {
		t.Fatal(err, len(tasks))
	}
	seen := map[string]bool{}
	for _, a := range tasks {
		checkScope(a)
		if !strings.Contains(a.prompt, "What determines queue depth?") || strings.Contains(a.prompt, "Keep the queue empty") != strings.HasPrefix(a.role, "stretch-") {
			t.Fatal("wrong comparison", a.role)
		}
		seen[a.provider+"/"+a.role] = true
	}
	for _, provider := range []string{"codex", "claude"} {
		if !seen[provider+"/control-queue"] || !seen[provider+"/stretch-queue"] {
			t.Fatal("missing pair", provider)
		}
	}
	for _, extra := range []string{`"brainstorm":true`, `"stretchGoals":true`} {
		if _, err := plan(`{` + scope + `,` + extra + `,"stretchQuestion":` + proposal + `}`); err == nil {
			t.Fatal("conflicting modes", extra)
		}
	}
	for _, field := range []string{"What determines queue depth?", "Keep the queue empty at peak."} {
		if _, err := plan(`{` + scope + `,"stretchQuestion":` + strings.Replace(proposal, field, " ", 1) + `}`); err == nil {
			t.Fatal("blank question or target")
		}
	}
	for _, bad := range []string{`{"brainstorm":true}`, `{"stretchQuestion":` + proposal + `}`, `{` + scope + `,"brainstorm":true,"stretchGoals":true}`, `{` + scope + `,"stretchQuestion":{}}`, `{` + scope + `,"stretchQuestion":null}`} {
		if _, err := plan(bad); err == nil {
			t.Fatal("unsafe dispatch", bad)
		}
	}
}

func TestLocoQuestions(t *testing.T) {
	config, err := readSystem("profiles/loco/system.json")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("profiles/loco/questions.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog map[string]jsontext.Value
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	for flow := range config.Flows {
		var c systemConfig
		if err := json.Unmarshal([]byte(`{"stretchQuestion":`+string(catalog[flow])+`}`), &c, json.RejectUnknownMembers(true)); err != nil {
			t.Fatal(flow, err)
		}
	}
}
