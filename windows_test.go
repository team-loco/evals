package main

import (
	"bufio"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestOversizeSourceKeepsOriginalCitations(t *testing.T) {
	text := "first line\n" + strings.Repeat("世", maxBytes) + "\nlast line"
	stream := fmt.Sprintf("abc blob %d\n%s\n", len(text), text)
	var inv inventory
	if err := inv.group("src", map[string]bool{".": true}, []blob{{"big.md", "abc"}}, bufio.NewReader(strings.NewReader(stream))); err != nil {
		t.Fatal(err)
	}
	inv.splitSources()
	if len(inv.units) < 2 || len(inv.gaps) == 0 {
		t.Fatalf("missing split disclosure: %d units %v", len(inv.units), inv.gaps)
	}
	tasks, err := (options{refresh: true}).tasks(inv, "")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var runes int
	for _, task := range tasks {
		if seen[task.key] {
			t.Fatal("repeated fragment would alias a lease")
		}
		seen[task.key] = true
		if task.role != "architecture" {
			continue
		}
		body := strings.Join(task.unit.sources["src/big.md"], "\n")
		if !utf8.ValidString(body) || len(body) > maxBytes {
			t.Fatal("invalid excerpt")
		}
		runes += strings.Count(body, "世")
	}
	if runes != maxBytes {
		t.Fatal("lost or duplicated text", runes)
	}
	last := tasks[len(tasks)-1]
	if !strings.Contains(last.prompt, "3: last line") {
		t.Fatal("renumbered original line")
	}
	claim := `{"findings":[{"file":"src/big.md","line":3,"quote":"last line","severity":"P2","issue":"fixture"}]}`
	findings, err := last.unit.validate(claim)
	if err != nil {
		t.Fatal(err)
	}
	store := testLedger(t, t.TempDir())
	if err := store.begin(nil, 1); err != nil {
		t.Fatal(err)
	}
	if err := store.register(tasks); err != nil {
		t.Fatal(err)
	}
	token, err := store.lease(&last)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.submit(last, token, attempt{}, findings); err != nil {
		t.Fatal(err)
	}
	replay, err := (options{store: store, ttl: time.Hour}).tasks(inv, "")
	if err != nil {
		t.Fatal(err)
	}
	got := replay[len(replay)-1].cached
	if len(got) != 1 || got[0].Line != 3 {
		t.Fatalf("lost source citation on replay: %+v", got)
	}
	if _, err := tasks[0].unit.validate(claim); err == nil {
		t.Fatal("verified unseen line")
	}
}

func TestLargePairIncludesEveryFragment(t *testing.T) {
	line := strings.Repeat("a", maxBytes/2-len("producer"))
	files := map[string][]string{"consumer": {"call()"}, "producer": {line, line + "end()"}}
	var inv inventory
	inv.boundary("call", files, []string{"consumer"}, []string{"producer"})
	total := 0
	for _, u := range inv.units {
		if u.sources["consumer"] == nil || strings.TrimSpace(strings.Join(u.sources["producer"], "")) == "" || u.size > maxBytes {
			t.Fatal("invalid boundary packet")
		}
		total += strings.Count(strings.Join(u.sources["producer"], ""), "a")
	}
	if total != 2*len(line) || len(inv.gaps) == 0 {
		t.Fatal("dropped producer context or missing disclosure")
	}
}

func TestBlankFileCannotReplaceProducer(t *testing.T) {
	var inv inventory
	files := map[string][]string{"consumer": {strings.Repeat("c", maxBytes*2)}, "doc.go": {" "}, "real.go": {"implementation()"}}
	inv.boundary("edge", files, []string{"consumer"}, []string{"doc.go", "real.go"})
	if len(inv.units) < 2 {
		t.Fatal("consumer was not split")
	}
	for _, u := range inv.units {
		if len(u.sources["real.go"]) == 0 {
			t.Fatal("empty fallback")
		}
	}
}
