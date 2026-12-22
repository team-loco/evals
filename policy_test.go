package main

import (
	"crypto/ed25519"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestControlScopeAndRetest(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := control{Files: []string{"api/*.go"}, Requirement: "Only owners can approve.", Authority: pub}
	p := policy{Controls: map[string]control{"approval": c}}
	files := map[string][]string{"api/auth.go": {"owner()"}, "unrelated.sql": {"select 1"}}
	now := time.Unix(100, 0)
	check := func(state string, a ...attestation) string {
		t.Helper()
		inv := inventory{units: []*unit{{name: "api", sources: files}}}
		err := p.enforce(&inv, a, now)
		if state == "reject" {
			if err == nil {
				t.Error("accepted invalid policy input")
			}
			return ""
		}
		if err != nil || len(inv.controls) != 1 || inv.controls[0].State != state || (len(inv.gaps) == 0) != (state == "attested") {
			t.Fatalf("want %s: %v %+v", state, err, inv)
		}
		tasks, err := (options{refresh: true}).tasks(inv, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, task := range tasks {
			if strings.Contains(task.prompt, "restricted-ref") {
				t.Fatal("private assessment sent to model")
			}
		}
		return inv.controls[0].Scope
	}
	a := attestation{Control: "approval", Scope: check("missing"), Expires: 200, Reference: "restricted-ref", Verdict: "fail"}
	a.Signature = ed25519.Sign(key, []byte("evals-assessment-v1\napproval\n"+a.Scope+"\nrestricted-ref\nfail\n200\n"))
	check("retest required", a)
	changed := a
	changed.Scope = strings.Repeat("0", 64)
	check("reject", changed)
	changed = a
	changed.Reference = "other"
	check("reject", changed)
	changed = a
	changed.Expires++
	check("reject", changed)
	a.Verdict = "pass"
	check("reject", a)
	a.Signature = ed25519.Sign(key, a.message())
	files["unrelated.sql"] = []string{"select 2"}
	check("attested", a)
	files["api/auth.go"] = []string{"owner() || delegate()"}
	check("stale", a)
	a.Scope = check("missing")
	a.Signature = ed25519.Sign(key, a.message())
	now = time.Unix(200, 0)
	check("expired", a)
	p.Deny = []string{"api"}
	check("reject")
}

func TestPolicyStopsProvider(t *testing.T) {
	d := t.TempDir()
	conf := filepath.Join(d, "policy.json")
	if err := os.WriteFile(conf, []byte(`{"deny":["testdata"]}`), 0600); err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(d, "evals")
	if b, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%s %v", b, err)
	}
	t.Setenv("HOME", d)
	adapter := filepath.Join(d, "adapter")
	marker := filepath.Join(d, "called")
	if err := os.WriteFile(adapter, []byte("#!/bin/sh\necho called >> \"$MARKER\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	run := func(want string, args ...string) {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"-cache", d, "-policy", conf, "-acpx", adapter, "-batch", "-out", filepath.Join(d, "run.json")}, args...)...)
		cmd.Env = append(os.Environ(), "MARKER="+marker)
		if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), want) {
			t.Fatalf("%v: %s %v", args, out, err)
		}
	}
	run("policy forbids", "testdata/broken.txt")
	run("policy forbids", "./testdata/broken.txt")
	if err := os.WriteFile(conf, []byte(`{"maxCalls":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	run("Partial review", "testdata/broken.txt")
	if got, err := os.ReadFile(marker); err != nil || string(got) != "called\n" {
		t.Fatalf("expected one dispatch, got %q %v", got, err)
	}
}
func TestPinnedInventory(t *testing.T) {
	p := policy{Pins: map[string]string{"repo": "abc"}}
	for _, inv := range []inventory{
		{snapshots: []string{"repo def"}},
		{snapshots: []string{"repo abc", "other def"}},
		{snapshots: []string{"repo abc"}, units: []*unit{{name: "selected"}}},
	} {
		if p.enforce(&inv, nil, time.Now()) == nil {
			t.Fatal("accepted unpinned input")
		}
	}
	if err := p.enforce(&inventory{snapshots: []string{"repo abc"}}, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
}
