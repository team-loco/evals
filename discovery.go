package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

type unit struct {
	excerpt  int
	offsets  map[string]int
	upstream string
	roles    []assignment
	name     string
	sources  map[string][]string
	size     int
	testing  bool
	coverage bool
}

type inventory struct {
	lockRegister []string
	controls     []assessment
	runtime      []string
	measurements []string
	units        []*unit
	snapshots    []string
	excluded     []string
	gaps         []string
}

func discover(ctx context.Context, args []string) (inventory, error) {
	var inv inventory
	selected := &unit{name: "selected", sources: make(map[string][]string)}
	seen := map[string]bool{}
	for _, arg := range args {
		info, err := os.Lstat(arg)
		if err != nil {
			return inv, err
		}
		if info.IsDir() {
			root, err := filepath.Abs(arg)
			if err != nil {
				return inv, err
			}
			label := filepath.Base(root)
			if seen[label] {
				return inv, fmt.Errorf("duplicate repository label %q", label)
			}
			seen[label] = true
			if err := inv.repository(ctx, root, label); err != nil {
				return inv, err
			}
			continue
		}
		if !filepath.IsLocal(arg) || !info.Mode().IsRegular() || info.Size() > maxBytes {
			return inv, fmt.Errorf("expected a small local regular file: %s", arg)
		}
		resolved, err := filepath.EvalSymlinks(arg)
		if err != nil {
			return inv, err
		}
		if resolved != filepath.Clean(arg) {
			return inv, errors.New("explicit paths cannot traverse symlinks")
		}
		data, err := os.ReadFile(resolved)
		if err != nil {
			return inv, err
		}
		if !isText(data) || selected.size+len(data) > maxBytes {
			return inv, errors.New("explicit inputs must be UTF-8 text and at most 128 KiB in total")
		}
		selected.add(filepath.ToSlash(resolved), data)
	}
	if len(selected.sources) > 0 {
		inv.units = append(inv.units, selected)
	}
	if len(inv.units) == 0 {
		return inv, fmt.Errorf("no reviewable sources (%d excluded, %d gaps)", len(inv.excluded), len(inv.gaps))
	}
	return inv, nil
}

func (u *unit) add(name string, data []byte) {
	u.size += len(data)
	u.sources[name] = strings.Split(string(data), "\n")
	u.testing = u.testing || testPath(name) || workflow(name)
}

func workflow(name string) bool {
	p := "/" + strings.ToLower(filepath.ToSlash(name))
	return strings.Contains(p, "/.github/workflows/") || path.Base(p) == ".gitlab-ci.yml" || path.Base(p) == "jenkinsfile"
}

func testPath(name string) bool {
	p := "/" + strings.ToLower(filepath.ToSlash(name))
	base := path.Base(p)
	for _, marker := range []string{"/test/", "/tests/", "/__tests__/", "/spec/", "/e2e/"} {
		if strings.Contains(p, marker) {
			return true
		}
	}
	for _, marker := range []string{"_test.", ".test.", ".spec.", "mock", "test.java", "test.kt"} {
		if strings.Contains(base, marker) {
			return true
		}
	}
	return strings.HasPrefix(base, "test_")
}

func isText(data []byte) bool { return utf8.Valid(data) && bytes.IndexByte(data, 0) < 0 }

func manifest(base string) bool {
	switch base {
	case "go.mod", "package.json", "Cargo.toml", "pyproject.toml", "pom.xml", "build.gradle", "build.gradle.kts", "Chart.yaml", "composer.json", "Gemfile", "mix.exs":
		return true
	}
	return false
}

func includeSource(name string) bool {
	base := path.Base(name)
	if manifest(base) || base == "Makefile" || base == "Jenkinsfile" || strings.HasPrefix(base, "Dockerfile") {
		return true
	}
	if strings.HasPrefix(base, ".env") || base == "package-lock.json" || base == "pnpm-lock.yaml" || base == "tsconfig.tsbuildinfo" {
		return false
	}
	switch strings.ToLower(path.Ext(base)) {
	case ".go", ".rs", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".vue", ".svelte", ".py", ".rb", ".ex", ".exs", ".java", ".kt", ".cs", ".c", ".cpp", ".h", ".hpp", ".swift", ".php", ".scala", ".sql", ".proto", ".graphql", ".tf", ".yaml", ".yml", ".sh", ".html", ".css", ".md", ".toml", ".xml", ".json", ".tpl", ".dart", ".bzl", ".gradle", ".lua", ".zig", ".m", ".ini":
		return true
	}
	return false
}

type blob struct{ name, hash string }
type blobData struct {
	name string
	data []byte
}

// Read only immutable Git objects. No checkout, filters, submodules or project commands.
func (inv *inventory) repository(ctx context.Context, root, label string) error {
	git := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1")
		return cmd
	}
	rev, err := git("rev-parse", "--show-prefix", "--verify", "HEAD").Output()
	if err != nil || len(rev) == 0 || rev[0] != '\n' {
		return fmt.Errorf("%s must be a Git root with a commit", label)
	}
	sha := strings.TrimSpace(string(rev))
	listing, err := git("ls-tree", "-rz", "--full-tree", sha).Output()
	if err != nil {
		return fmt.Errorf("inventory %s: %w", label, err)
	}
	inv.snapshots = append(inv.snapshots, label+" "+sha)
	roots := map[string]bool{".": true}
	var inputs []blob
	var requests strings.Builder
	for record := range bytes.SplitSeq(listing, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		meta, name, ok := strings.Cut(string(record), "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 || !utf8.ValidString(name) || strings.ContainsAny(name, "\r\n\t") {
			return fmt.Errorf("unsupported Git path in %s", label)
		}
		if fields[0] == "160000" {
			inv.gaps = append(inv.gaps, label+"/"+name+" is a separate Git submodule")
			continue
		}
		if (fields[0] != "100644" && fields[0] != "100755") || !includeSource(name) {
			inv.excluded = append(inv.excluded, label+"/"+name)
			continue
		}
		if manifest(path.Base(name)) {
			roots[path.Dir(name)] = true
		}
		inputs = append(inputs, blob{name, fields[2]})
		requests.WriteString(fields[2] + "\n")
	}
	cmd := git("cat-file", "--batch")
	cmd.Stdin = strings.NewReader(requests.String())
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	first := len(inv.units)
	readErr := inv.group(label, roots, inputs, bufio.NewReader(pipe))
	if readErr != nil {
		readErr = errors.Join(readErr, pipe.Close())
	}
	if err := errors.Join(readErr, cmd.Wait()); err != nil {
		return err
	}
	inv.coverageMap(label, inv.units[first:])
	return nil
}

func (inv *inventory) group(label string, roots map[string]bool, inputs []blob, r *bufio.Reader) error {
	current := map[string]*unit{}
	parts := map[string]int{}
	for _, item := range inputs {
		name := label + "/" + item.name
		header, err := r.ReadString('\n')
		if err != nil {
			return err
		}
		var hash, kind string
		var size int64
		if _, err := fmt.Sscan(header, &hash, &kind, &size); err != nil || hash != item.hash || kind != "blob" || size < 0 {
			return fmt.Errorf("bad git object for %s", name)
		}
		if size > 2<<20 {
			if _, err := io.CopyN(io.Discard, r, size+1); err != nil {
				return err
			}
			inv.gaps = append(inv.gaps, name+" exceeds 2 MiB")
			continue
		}
		data := make([]byte, size+1)
		if _, err := io.ReadFull(r, data); err != nil {
			return err
		}
		data = data[:size]
		if !isText(data) {
			inv.gaps = append(inv.gaps, name+" is not UTF-8 text")
			continue
		}
		dir := path.Dir(item.name)
		for !roots[dir] {
			dir = path.Dir(dir)
		}
		key := path.Join(label, dir)
		u := current[key]
		if u == nil || u.size+len(data) > maxBytes {
			parts[key]++
			if parts[key] == 2 {
				inv.gaps = append(inv.gaps, key+" split across prompts. Cross-group relationships, including tests and their implementations, are unverified.")
			}
			u = &unit{name: fmt.Sprintf("%s [part %d]", key, parts[key]), sources: map[string][]string{}}
			current[key] = u
			inv.units = append(inv.units, u)
		}
		u.add(name, data)
	}
	return nil
}

func (inv inventory) plan(w io.Writer) {
	for _, lock := range inv.lockRegister {
		fmt.Fprintln(w, lock)
	}
	for _, c := range inv.controls {
		fmt.Fprintln(w, "Control", c.Control, c.State, c.Scope)
	}
	for _, rev := range inv.snapshots {
		fmt.Fprintln(w, "Snapshot", rev)
	}
	for _, u := range inv.units {
		fmt.Fprintln(w, "Unit", u.name)
		for _, name := range sortedPaths(u) {
			fmt.Fprintln(w, "  include", name)
		}
	}
	for _, name := range inv.excluded {
		fmt.Fprintln(w, "Excluded", name)
	}
	for _, reason := range inv.gaps {
		fmt.Fprintln(w, "Gap", reason)
	}
}

func sortedPaths(u *unit) []string {
	paths := make([]string, 0, len(u.sources))
	for name := range u.sources {
		paths = append(paths, name)
	}
	slices.Sort(paths)
	return paths
}

// The CI reviewer sees module boundaries even when a module contains no tests.
// The map changes with topology, not with each new line of implementation.
func (inv *inventory) coverageMap(label string, units []*unit) {
	if len(units) == 0 {
		return
	}
	var lines []string
	var workflows []blobData
	for _, u := range units {
		tests := []string{}
		var manifests []string
		for _, name := range sortedPaths(u) {
			switch {
			case workflow(name):
				workflows = append(workflows, blobData{name, []byte(strings.Join(u.sources[name], "\n"))})
			case manifest(path.Base(name)):
				manifests = append(manifests, name)
			case testPath(name):
				tests = append(tests, name)
			}
		}
		lines = append(lines, fmt.Sprintf("%s | files %d | manifests %v | test candidates %d", u.name, len(u.sources), manifests, len(tests)))
		lines = append(lines, tests...)
	}
	summary := strings.Join(lines, "\n")
	if len(summary) > maxBytes {
		inv.gaps = append(inv.gaps, label+" CI map exceeds 128 KiB")
		return
	}
	part := 0
	next := func() *unit {
		part++
		ci := &unit{name: fmt.Sprintf("%s CI map [part %d]", label, part), sources: map[string][]string{}, coverage: true}
		ci.add("@inventory/"+label, []byte(summary))
		inv.units = append(inv.units, ci)
		return ci
	}
	ci := next()
	for _, w := range workflows {
		if len(summary)+len(w.data) > maxBytes {
			inv.gaps = append(inv.gaps, w.name+" cannot fit alongside CI map")
			continue
		}
		if ci.size+len(w.data) > maxBytes {
			ci = next()
		}
		ci.add(w.name, w.data)
	}
	if part > 1 {
		inv.gaps = append(inv.gaps, label+" CI selection spans prompts. Cross-workflow behavior remains unverified.")
	}
}
