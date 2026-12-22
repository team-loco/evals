package main

import (
	"strings"
	"testing"
)

func TestLockReview(t *testing.T) {
	files := map[string][]string{
		"db/jobs.sql":   {"-- name: ClaimJob :one", "SELECT id FROM jobs FOR NO KEY UPDATE SKIP LOCKED;", "-- FOR UPDATE"},
		"api/worker.go": {"package api", "func claim(){ q.ClaimJob(ctx) }"},
	}
	var inv inventory
	if err := inv.locks(files, nil); err != nil {
		t.Fatal(err)
	}
	if len(inv.gaps) != 1 || len(inv.lockRegister) != 1 || len(inv.units) != 1 || inv.units[0].sources["api/worker.go"] == nil {
		t.Fatalf("missing caller or candidate %+v", inv)
	}
	hash, err := scopeDigest(files)
	if err != nil {
		t.Fatal(err)
	}
	zero, one := 0, 1
	trial := lockTrial{Source: "db/jobs.sql:2", Digest: hash, Invariant: "each job has one owner", Protocol: "two workers, isolated fixture", WithViolations: &zero, WithoutViolations: &one, Pool: 4, Waiters: 1, WaitMS: []float64{50}, AcquireMS: []float64{3}, BaselineMS: []float64{2}, UnrelatedMS: append([]float64{90, 40}, make([]float64, 18)...), RecoveredMS: []float64{1}, Timeouts: &zero, LimitMS: 40}
	var boundary inventory
	if err := boundary.locks(files, []lockTrial{trial}); err != nil || len(boundary.measurements) != 1 || !strings.Contains(boundary.measurements[0], "exceeded=false") {
		t.Fatalf("wrong p95 boundary %v %v", boundary.measurements, err)
	}
	trial.UnrelatedMS[1] = 41
	trial.Revision = "a"
	changedPool := inventory{snapshots: []string{"db b", "other a"}}
	if err := changedPool.locks(files, []lockTrial{trial}); err != nil || len(changedPool.gaps) != 1 || len(changedPool.measurements) != 0 {
		t.Fatal("trial survived revision change while SQL stayed identical", err)
	}
	measured := inventory{snapshots: []string{"db a"}}
	if err := measured.locks(files, []lockTrial{trial}); err != nil {
		t.Fatal(err)
	}
	if len(measured.measurements) != 1 || !strings.Contains(measured.measurements[0], "exceeded=true") || len(measured.gaps) != 0 {
		t.Fatalf("suppressed budget overrun %+v", measured)
	}
	tasks, err := (options{refresh: true}).tasks(measured, "")
	if err != nil || len(tasks) != 2 {
		t.Fatal("missing reviewers", err)
	}
	for _, task := range tasks {
		for _, want := range []string{"violations with/without 0/1", "[50 3 2 41 1]", "q.ClaimJob(ctx)"} {
			if !strings.Contains(task.prompt, want) {
				t.Errorf("%s missing %s", task.role, want)
			}
		}
	}
	files["api/worker.go"][1] = "func claim(){defer slow(); q.ClaimJob(ctx)}"
	stale := inventory{snapshots: measured.snapshots}
	if err := stale.locks(files, []lockTrial{trial}); err != nil || len(stale.gaps) != 1 || !strings.Contains(stale.gaps[0], "stale") || len(stale.measurements) > 0 {
		t.Fatal("stale trial reused")
	}
}

func TestExplicitLockSites(t *testing.T) {
	var inv inventory
	if err := inv.locks(map[string][]string{"db.sql": {"-- name: Hold :exec", "LOCK TABLE jobs IN EXCLUSIVE MODE;", "-- name: Elect :one", "SELECT pg_try_advisory_xact_lock(1);"}, "jobs.go": {"q.Hold(ctx)"}, "leader.go": {"q.Elect(ctx)"}}, nil); err != nil {
		t.Fatal(err)
	}
	if len(inv.lockRegister) != 2 || !strings.Contains(inv.lockRegister[0], "db.sql:2 ") || !strings.Contains(inv.lockRegister[1], "db.sql:4 ") {
		t.Fatal(inv.lockRegister)
	}
	if len(inv.units) != 1 || inv.units[0].sources["jobs.go"] == nil || inv.units[0].sources["leader.go"] == nil {
		t.Fatal("missing callers")
	}
}

func TestMultilineLockCandidates(t *testing.T) {
	var inv inventory
	files := map[string][]string{
		"queue.sql": {"-- name: Claim :one", "SELECT * FROM jobs FOR -- claim only available jobs", " NO KEY", " UPDATE SKIP LOCKED;", "-- FOR UPDATE", "-- name: Elect :one", "SELECT pg_try_advisory_xact_lock", " (1);"},
		"jobs.go":   {"q.Claim(ctx)"}, "leader.go": {"q.Elect(ctx)"},
	}
	if err := inv.locks(files, nil); err != nil {
		t.Fatal(err)
	}
	if len(inv.lockRegister) != 2 || !strings.Contains(inv.lockRegister[0], "queue.sql:2 ") || !strings.Contains(inv.lockRegister[1], "queue.sql:7 ") {
		t.Fatal("wrong lock sites", inv.lockRegister)
	}
	if len(inv.units) != 1 || inv.units[0].sources["jobs.go"] == nil || inv.units[0].sources["leader.go"] == nil {
		t.Fatal("lost callers")
	}
}
