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
	a.Signature = ed25519.Sign(key, a.message())
	check("retest required", a)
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
	adapter := filepath.Join(d, "adapter")
	marker := filepath.Join(d, "called")
	if err := os.WriteFile(adapter, []byte("#!/bin/sh\ntouch \"$MARKER\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "-cache", d, "-policy", conf, "-acpx", adapter, "testdata/broken.txt")
	cmd.Env = append(os.Environ(), "MARKER="+marker)
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "policy forbids") {
		t.Fatalf("wrong refusal: %s %v", out, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("provider called")
	}
}
