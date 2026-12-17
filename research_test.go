package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestResearchRefreshInvalidatesOnlyWhenEvidenceChanges(t *testing.T) {
	o := options{cache: t.TempDir(), ttl: time.Hour}
	calls := 0
	tag := "v1"
	client := &http.Client{Transport: fixtureTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Host != "api.github.com" || req.Method != "GET" || req.URL.RawQuery != "" || req.Body != nil || req.Header.Get("Authorization") != "" {
			t.Fatalf("unexpected research request %v", req)
		}
		var response string
		switch req.URL.Path {
		case "/repos/org/testing":
			response = `{"full_name":"org/testing","description":"Tool"}`
		case "/repos/org/testing/releases/latest":
			response = fmt.Sprintf(`{"tag_name":"%s","body":"new feature"}`, tag)
		default:
			t.Fatalf("unexpected request path %v", req)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
	})}
	u := &unit{name: "subject", sources: map[string][]string{"suite_test.go": {"private source"}}, testing: true}
	o.plan = true
	if _, err := o.research(t.Context(), "org/testing", time.Hour, client); err == nil || calls != 0 {
		t.Fatal("cold plan fetched research or hid a missing source")
	}
	o.plan = false
	run := func(ttl time.Duration, wantCached bool) {
		t.Helper()
		refs, err := o.research(t.Context(), "org/testing", ttl, client)
		if err != nil {
			t.Fatal(err)
		}
		body, links, err := referenceContext(refs)
		if err != nil || len(links) != 1 || !strings.HasSuffix(links[0], tag) {
			t.Fatalf("wrong provenance %v %v", links, err)
		}
		tasks, err := o.tasks(inventory{units: []*unit{u}}, body)
		if err != nil || len(tasks) != 4 {
			t.Fatalf("unexpected tasks %v %v", tasks, err)
		}
		for _, task := range tasks {
			if !strings.Contains(task.prompt, "new feature") || !strings.Contains(task.prompt, tag) || (task.cached != nil) != wantCached {
				t.Fatalf("stale context or result in %s", task.role)
			}
			if err := saveEntry(o.cache, task.key, []byte(`{"findings":[]}`)); err != nil {
				t.Fatal(err)
			}
		}
	}
	run(time.Hour, false)
	run(time.Hour, true)
	if calls != 2 {
		t.Fatalf("warm run used network: %d requests", calls)
	}
	run(0, true)
	tag = "v2"
	run(0, false)
	if calls != 6 {
		t.Fatalf("expected two refreshes, got %d requests", calls)
	}
	if _, err := o.research(t.Context(), "https://other.example/a", time.Hour, client); err == nil || calls != 6 {
		t.Fatal("unapproved source contacted")
	}
}
