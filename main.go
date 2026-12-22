package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const maxBytes = 128 * 1024

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context) (runErr error) {
	recoverID := flag.String("recover", "", "re-export a completed run by ID to a new -out file")
	policyFile := flag.String("policy", "", "trusted local scope, budget and security controls")
	recordsFile := flag.String("assessments", "", "signed control metadata, requires -policy")
	requireCodex := flag.Bool("require-codex", false, "require the local Codex model pair and prohibit Claude dispatch")
	self := flag.Bool("self", false, "review the built evaluator and score two release controls")
	profile := flag.String("profile", "", "plain text review objectives")
	prices := flag.String("rates", "", "JSON model rates in USD per million tokens")
	retry := flag.Bool("retry", false, "retry a failed review once, recording both attempts")
	exe := flag.String("acpx", "node_modules/.bin/acpx", "path to the installed acpx executable")
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	var opts options
	flag.StringVar(&opts.cache, "cache", filepath.Join(cache, "team-loco", "evals"), "private result and research cache directory")
	flag.BoolVar(&opts.plan, "plan", false, "list committed inputs and maximum calls without network or model use")
	flag.BoolVar(&opts.batch, "batch", false, "process a bounded part of the queue and mark the remainder pending")
	flag.BoolVar(&opts.refresh, "refresh", false, "rerun reviewers, replacing previous results on success")
	flag.IntVar(&opts.limit, "max-calls", 12, "hard cap including optional retries")
	flag.StringVar(&opts.epoch, "epoch", "", "invalidation label for model or operating assumptions")
	flag.DurationVar(&opts.ttl, "ttl", 30*24*time.Hour, "maximum result age")
	papers := flag.String("papers", "", "public Crossref title phrase for research abstracts")
	topic := flag.String("topic", "", "discover public candidates for one explicit GitHub topic")
	projects := flag.String("research", "", "comma-separated public GitHub projects, owner/repo")
	fetch := flag.Bool("fetch-research", false, "refresh public references without reviewing code")
	researchTTL := flag.Duration("research-ttl", 7*24*time.Hour, "maximum age of public evidence")
	traces := flag.String("traces", "", "OTLP JSON export, implies -system")
	system := flag.Bool("system", false, "include specialists, topology and independent challenges")
	configPath := flag.String("config", "", "system journeys and experiments JSON (implies -system)")
	output := flag.String("out", "", "new JSON report path (default private timestamped file)")
	baseline := flag.String("baseline", "", "compare with a previous JSON report")
	flag.Parse()
	var ruleset policy
	var records []attestation
	if *policyFile != "" {
		if *self || *recoverID != "" || *fetch {
			return errors.New("apply -policy only to target reviews")
		}
		if err := readOperatorInput(*policyFile, &ruleset); err != nil {
			return err
		}
		if ruleset.MaxCalls != nil {
			opts.limit = min(opts.limit, *ruleset.MaxCalls)
		}
		if !ruleset.AllowResearch && (*papers != "" || *topic != "" || *projects != "") {
			return errors.New("policy prohibits outbound research")
		}
		*system = true
	}
	if *recordsFile != "" {
		if *policyFile == "" {
			return errors.New("assessments require a trusted policy")
		}
		if err := readOperatorInput(*recordsFile, &records); err != nil {
			return err
		}
	}
	var previous *document
	if *baseline != "" {
		d, err := readBaseline(*baseline)
		if err != nil {
			return err
		}
		previous = &d
	}
	if *output != "" && !opts.plan {
		if _, err := os.Lstat(*output); err == nil {
			return fmt.Errorf("report path already exists: %s", *output)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(*output), 0700); err != nil {
			return err
		}
	}
	if *recoverID != "" {
		if *output == "" || flag.NArg() != 0 || opts.plan || *self || *fetch {
			return errors.New("-recover requires -out and no evaluation inputs")
		}
		store, err := openLedger(opts.cache, true)
		if err != nil {
			return err
		}
		if store != nil {
			defer func() { runErr = errors.Join(runErr, store.db.Close()) }()
		}
		data, err := store.recover(*recoverID)
		if err != nil {
			return err
		}
		return writeReport(*output, data)
	}
	if *configPath != "" || *traces != "" {
		*system = true
	}
	if *fetch && ((*projects == "" && *topic == "" && *papers == "") || opts.plan || flag.NArg() != 0) {
		return errors.New("use -fetch-research with -papers, -research or -topic and no inputs or -plan")
	}
	if *fetch {
		*researchTTL = 0
	}
	if *self {
		if flag.NArg() != 0 || *profile != "" || *fetch || *system || *topic != "" || *papers != "" || *projects != "" {
			return errors.New("-self uses the embedded profile and inputs only")
		}
		*system = true
	}
	if !*self && !*fetch && flag.NArg() == 0 {
		return errors.New("usage: evals [flags] file-or-git-root ...")
	}
	if opts.batch && (opts.refresh || opts.ttl == 0) {
		return errors.New("-batch requires reusable cached results")
	}
	if opts.ttl < 0 || *researchTTL < 0 || opts.limit < 0 || opts.cache == "" {
		return errors.New("invalid limits or cache path")
	}
	client := researchClient()
	if *topic != "" {
		names, err := opts.candidates(ctx, *topic, *researchTTL, client)
		if err != nil {
			return err
		}
		if *projects != "" {
			names += "," + *projects
		}
		*projects = names
	}
	refs, err := opts.research(ctx, *projects, *researchTTL, client)
	if err != nil {
		return err
	}
	contextData, links, err := referenceContext(refs)
	if err != nil {
		return err
	}
	extra, sources, err := opts.papers(ctx, *papers, *researchTTL, client)
	if err != nil {
		return err
	}
	links = append(links, sources...)
	contextData += extra
	if *fetch {
		for _, link := range links {
			fmt.Println(link)
		}
		return nil
	}
	bin, err := filepath.Abs(*exe)
	if err != nil {
		return err
	}
	rates, err := readRates(*prices)
	if err != nil {
		return err
	}
	goal := "Assess whether the design is necessary, reliable and resource efficient."
	if *profile != "" {
		data, err := os.ReadFile(*profile)
		if err != nil {
			return err
		}
		goal = string(data)
	}
	opts.bin, opts.retry, opts.goal = bin, *retry, goal
	if len(goal) > maxBytes {
		return errors.New("profile exceeds 128 KiB")
	}
	var inv inventory
	if *self {
		inv, opts.goal, err = selfReview()
		if err != nil {
			return err
		}
	} else {
		inv, err = discover(ctx, flag.Args())
		if err != nil {
			return err
		}
		if *policyFile != "" {
			if err := ruleset.enforce(&inv, records, time.Now()); err != nil {
				return err
			}
		}
		if *traces != "" {
			if err := inv.readTraces(*traces); err != nil {
				return err
			}
		}
		if *system {
			config, err := readSystem(*configPath)
			if err != nil {
				return err
			}
			if err := inv.system(config); err != nil {
				return err
			}
		}
	}
	inv.splitSources()
	if opts.plan {
		inv.plan(os.Stdout)
	}
	opts.store, err = openLedger(opts.cache, opts.plan)
	if err != nil {
		return err
	}
	if opts.store != nil {
		defer func() { runErr = errors.Join(runErr, opts.store.db.Close()) }()
	}
	opts.models, err = loadRouting(*requireCodex)
	if err != nil {
		return err
	}
	opts.history, err = opts.store.feedback(previous)
	if err != nil {
		return err
	}
	tasks, err := opts.tasks(inv, contextData)
	if err != nil {
		return err
	}
	combined := report{coverage: inv.lockRegister, store: opts.store, Gaps: inv.gaps, units: len(inv.units), excluded: inv.excluded, snapshots: inv.snapshots, links: links}
	for _, c := range inv.controls {
		combined.coverage = append(combined.coverage, "control "+c.Control+" · "+c.State)
	}
	if err := opts.evaluate(ctx, tasks, &combined); err != nil {
		return err
	}
	if opts.plan {
		if *system {
			fmt.Println("Each returned claim adds a challenger within the remaining call budget. Repeat with -batch to finish pending work.")
		}
		return nil
	}
	if *system {
		if err := opts.challenge(ctx, &combined, contextData); err != nil {
			combined.Gaps = append(combined.Gaps, "challenge incomplete: "+plain(err.Error()))
		}
	}
	if *self {
		opts.models.scoreControls(&combined)
	}
	combined.quality()
	if err := combined.export(inv, rates, *output, previous); err != nil {
		return err
	}
	if err := combined.print(os.Stdout, rates); err != nil {
		return err
	}
	if len(combined.Gaps) > 0 {
		return errors.New("partial evaluation")
	}
	return nil
}

func readRates(path string) (map[string]rate, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string]map[string]*float64
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	rates := make(map[string]rate)
	for model, m := range raw {
		for _, key := range []string{"input", "read", "write", "output"} {
			if v, ok := m[key]; !ok || v == nil || *v < 0 || len(m) != 4 {
				return nil, fmt.Errorf("invalid rate card for %s", model)
			}
		}
		rates[model] = rate{*m["input"], *m["read"], *m["write"], *m["output"]}
	}
	return rates, nil
}

func (a *attempt) execute(parent context.Context, bin, prompt string, u *unit) (findings []finding, err error) {
	dir, err := os.MkdirTemp("", "evals-*")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	args := []string{"--format", "json", "--json-strict", "--no-fs", "--no-terminal", "--deny-all", "--allowed-tools", "", "--timeout", "270"}
	if a.RequestedModel != "" {
		args = append(args, "--model", a.RequestedModel)
	}
	cmd := exec.CommandContext(ctx, bin, append(args, a.Provider, "exec")...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(prompt)
	cmd.WaitDelay = 5 * time.Second
	stream, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	text, parseErr := a.consumeBounded(stream, 32<<20)
	if parseErr != nil {
		cancel()
	}
	if err := cmd.Wait(); err != nil {
		return nil, errors.Join(parseErr, err)
	}
	if parseErr != nil {
		return nil, parseErr
	}
	if a.RequestedModel != "" {
		if _, ok := a.Models[a.RequestedModel]; !ok || len(a.Models) != 1 {
			return nil, fmt.Errorf("provider did not confirm requested model %s", a.RequestedModel)
		}
	}
	return u.validate(text)
}

func (u *unit) validate(text string) ([]finding, error) {
	// Accept a single, fully fenced JSON document. Never extract a plausible
	// fragment from prose or discard a second answer.
	text = strings.TrimSpace(text)
	if body, ok := strings.CutPrefix(text, "```json\n"); ok {
		if payload, closed := strings.CutSuffix(body, "\n```"); closed {
			text = payload
		}
	}
	var result review
	if json.Unmarshal([]byte(text), &result, json.RejectUnknownMembers(true)) != nil || result.Findings == nil {
		return nil, errors.New("invalid findings JSON")
	}
	brainstorm := len(u.roles) > 0 && u.roles[0].role == "brainstorm"
	if brainstorm && len(result.Findings) > 3 {
		return nil, errors.New("too many brainstorm proposals")
	}
	for _, f := range result.Findings {
		if f.OriginalSeverity != "" || f.EvidenceGroup != "" {
			return nil, errors.New("reviewer supplied derived metadata")
		}
		if err := u.validateBehavior(f.Behavior); err != nil {
			return nil, err
		}
		if (f.Proposal.Topic != "") != brainstorm {
			return nil, errors.New("proposal required only for brainstorm reviews")
		}
		lines := u.sources[f.File]
		index := f.Line - u.offsets[f.File] - 1
		if index < 0 || index >= len(lines) || !meaningfulQuote(f.Quote) || !strings.Contains(lines[index], f.Quote) {
			return nil, errors.New("source evidence did not match")
		}
		switch f.Severity {
		case "P0", "P1", "P2", "P3":
		default:
			return nil, errors.New("invalid severity")
		}
		if strings.TrimSpace(f.Issue) == "" {
			return nil, errors.New("empty issue")
		}
	}
	return result.Findings, nil
}

func meaningfulQuote(s string) bool {
	count := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			count++
		}
		if count >= 3 {
			return true
		}
	}
	return false
}
