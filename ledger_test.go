package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func testLedger(t *testing.T, dir string) *ledger {
	t.Helper()
	l, err := openLedger(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := l.db.Close(); err != nil {
			t.Error(err)
		}
	})
	return l
}

func TestFenceAndRecovery(t *testing.T) {
	dir := t.TempDir()
	first := testLedger(t, dir)
	second := testLedger(t, dir)
	task1 := task{unit: &unit{name: "worker", sources: map[string][]string{"worker.go": {"current"}}}, key: "same", assignment: assignment{"codex", "architecture", ""}}
	for _, store := range []*ledger{first, second} {
		if err := store.begin([]string{"commit"}, 1); err != nil {
			t.Fatal(err)
		}
		if err := store.register([]task{task1}); err != nil {
			t.Fatal(err)
		}
	}
	stale, err := first.lease(&task1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.lease(&task1); err == nil {
		t.Fatal("concurrent dispatch")
	}
	if _, err := first.db.Exec("UPDATE attempts SET expires=0 WHERE token=?", stale); err != nil {
		t.Fatal(err)
	}
	if err := first.submit(task1, stale, attempt{}, []finding{}); err == nil {
		t.Fatal("expired lease accepted before reassignment")
	}
	current, err := second.lease(&task1)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.submit(task1, current, attempt{}, []finding{{Severity: "P1", File: "worker.go", Line: 1, Quote: "current", Issue: "current"}}); err != nil {
		t.Fatal(err)
	}
	if err := first.submit(task1, stale, attempt{}, []finding{}); err == nil {
		t.Fatal("accepted stale worker")
	}
	queued := task1
	queued.ttl = time.Hour
	reused := (options{store: first}).execute(t.Context(), queued)
	if len(reused.Attempts) != 0 || reused.reused != 1 || len(reused.Findings) != 1 || reused.Findings[0].Issue != "current" {
		t.Fatalf("lost current result %+v", reused)
	}
	if _, err := second.lease(&task1); err == nil {
		t.Fatal("exceeded budget")
	}
	file := filepath.Join(dir, "taken")
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := (report{store: second, Gaps: []string{"unfinished"}}).export(inventory{}, nil, file, nil); err == nil {
		t.Fatal("replaced file")
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "original" {
		t.Fatalf("changed original %q %v", got, err)
	}
	for _, l := range []*ledger{first, second} {
		if err := l.db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	backup := t.TempDir()
	db, err := os.ReadFile(filepath.Join(dir, "reviews.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backup, "reviews.sqlite"), db, 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(backup, "report.json")
	if b, err := exec.Command("go", "run", ".", "-recover", second.run, "-cache", backup, "-out", out).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", b, err)
	}
	data, err := os.ReadFile(out)
	if err != nil || !bytes.Contains(data, []byte("unfinished")) {
		t.Fatalf("lost report after export failure %v", err)
	}
	restored := testLedger(t, backup)
	if _, err := restored.db.Exec("UPDATE runs SET report='tampered' WHERE id=?", second.run); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.recover(second.run); err == nil {
		t.Fatal("accepted changed report")
	}
}
