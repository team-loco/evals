package main

import (
	"bytes"
	"os"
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
	task1 := task{unit: &unit{name: "worker"}, key: "same", assignment: assignment{"codex", "architecture", ""}}
	for _, store := range []*ledger{first, second} {
		if err := store.begin([]string{"commit"}, 1); err != nil {
			t.Fatal(err)
		}
		if err := store.register([]task{task1}); err != nil {
			t.Fatal(err)
		}
	}
	stale, err := first.lease(task1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.lease(task1); err == nil {
		t.Fatal("concurrent dispatch")
	}
	if _, err := first.db.Exec("UPDATE attempts SET expires=0 WHERE token=?", stale); err != nil {
		t.Fatal(err)
	}
	current, err := second.lease(task1)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.submit(task1, current, attempt{}, []finding{{Issue: "current"}}); err != nil {
		t.Fatal(err)
	}
	if err := first.submit(task1, stale, attempt{}, []finding{}); err == nil {
		t.Fatal("accepted stale worker")
	}
	got, err := first.lookup("same", time.Hour)
	if err != nil || !bytes.Contains(got, []byte("current")) {
		t.Fatalf("lost current result %s %v", got, err)
	}
	if _, err := second.lease(task1); err == nil {
		t.Fatal("exceeded budget")
	}
	file := filepath.Join(dir, "taken")
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := (report{store: second, Gaps: []string{"unfinished"}}).export(inventory{}, nil, file, nil); err == nil {
		t.Fatal("replaced file")
	}
	restored := testLedger(t, dir)
	data, err := restored.recover(second.run)
	if err != nil || !bytes.Contains(data, []byte("unfinished")) {
		t.Fatalf("lost report after export failure %v", err)
	}
	if _, err := restored.db.Exec("UPDATE runs SET report='tampered' WHERE id=?", second.run); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.recover(second.run); err == nil {
		t.Fatal("accepted changed report")
	}
}
