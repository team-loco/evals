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
	for _, a := range tasks {
		if strings.Contains(a.prompt, "private") || !strings.Contains(a.prompt, "ack(queue)") {
			t.Fatal("wrong scope")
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
		if err != nil || !strings.Contains(string(b), "Keep the queue empty") {
			t.Fatal("proposal lost", err)
		}
	}
	tasks, err = plan(`{` + scope + `,"stretchQuestion":` + proposal + `}`)
	if err != nil || len(tasks) != 4 {
		t.Fatal(err, len(tasks))
	}
	seen := map[string]bool{}
	for _, a := range tasks {
		if !strings.Contains(a.prompt, "What determines queue depth?") || strings.Contains(a.prompt, "Keep the queue empty") != strings.HasPrefix(a.role, "stretch-") {
			t.Fatal("wrong comparison", a.role)
		}
		seen[a.provider+"/"+a.role] = true
	}
	if len(seen) != 4 {
		t.Fatal("missing pair")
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
