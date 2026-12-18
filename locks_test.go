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
	trial := lockTrial{Source: "db/jobs.sql:2", Digest: hash, Invariant: "each job has one owner", Protocol: "two workers, isolated fixture", WithViolations: &zero, WithoutViolations: &one, Pool: 4, Waiters: 1, WaitMS: []float64{50}, AcquireMS: []float64{3}, BaselineMS: []float64{2}, UnrelatedMS: []float64{75}, RecoveredMS: []float64{1}, Timeouts: &zero, LimitMS: 40}
	var measured inventory
	if err := measured.locks(files, []lockTrial{trial}); err != nil {
		t.Fatal(err)
	}
	if len(measured.measurements) != 1 || !strings.Contains(measured.measurements[0], "exceeded=true") || len(measured.gaps) != 0 {
		t.Fatalf("suppressed budget overrun %+v", measured)
	}
	files["api/worker.go"][1] = "func claim(){defer slow(); q.ClaimJob(ctx)}"
	var stale inventory
	if err := stale.locks(files, []lockTrial{trial}); err != nil || len(stale.gaps) != 1 || !strings.Contains(stale.gaps[0], "stale") || len(stale.measurements) > 0 {
		t.Fatal("stale trial reused")
	}
}
