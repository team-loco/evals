package main

import (
	"crypto/ed25519"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"
)

// Policy and attestations are operator inputs. Only approved source paths and
// review objectives enter provider prompts. No provider can grant an exception.
type policy struct {
	MaxCalls      *int               `json:"maxCalls"`
	AllowResearch bool               `json:"allowResearch"`
	Deny          []string           `json:"deny"`
	Pins          map[string]string  `json:"pins"`
	Controls      map[string]control `json:"controls"`
}
type control struct {
	Files       []string          `json:"files"`
	Requirement string            `json:"requirement"`
	Authority   ed25519.PublicKey `json:"authority"`
}
type attestation struct {
	Control   string `json:"control"`
	Scope     string `json:"scope"`
	Reference string `json:"reference"`
	Verdict   string `json:"verdict"`
	Expires   int64  `json:"expires"`
	Signature []byte `json:"signature"`
}
type assessment struct {
	Control   string `json:"control"`
	Scope     string `json:"scope"`
	State     string `json:"state"`
	Reference string `json:"reference,omitempty"`
	Expires   int64  `json:"expires,omitempty"`
}

func scopeDigest(input any) (string, error) {
	data, err := json.Marshal(input, json.Deterministic(true))
	if err != nil {
		return "", err
	}
	return digest(data), nil
}
func readOperatorInput(file string, target any) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if len(data) > maxBytes || strings.TrimSpace(string(data)) == "null" {
		return errors.New("expected non-null operator input up to 128 KiB")
	}
	return json.Unmarshal(data, target, json.RejectUnknownMembers(true))
}

func (p policy) enforce(inv *inventory, records []attestation, now time.Time) error {
	if len(p.Pins) > 0 {
		if len(inv.snapshots) != len(p.Pins) {
			return errors.New("policy requires exact repository set")
		}
		for _, rev := range inv.snapshots {
			idx := strings.LastIndexByte(rev, ' ')
			if idx < 0 || p.Pins[rev[:idx]] != rev[idx+1:] {
				return errors.New("snapshot does not match policy pin")
			}
		}
	}
	files := map[string][]string{}
	for _, u := range inv.units {
		if u.coverage {
			continue
		}
		if len(p.Pins) > 0 && u.name == "selected" {
			return errors.New("cannot mix explicit files with pinned snapshots")
		}
		for name, lines := range u.sources {
			for _, pattern := range p.Deny {
				matched, err := path.Match(pattern, name)
				if err != nil {
					return err
				}
				if matched || strings.HasPrefix(name, strings.TrimSuffix(pattern, "/")+"/") {
					return errors.New("policy forbids a selected source")
				}
			}
			files[name] = lines
		}
	}
	byID := map[string]attestation{}
	for _, a := range records {
		if _, ok := p.Controls[a.Control]; !ok {
			return errors.New("assessment outside configured controls")
		}
		if _, ok := byID[a.Control]; ok {
			return errors.New("multiple assessments for one control")
		}
		byID[a.Control] = a
	}
	for _, id := range slices.Sorted(maps.Keys(p.Controls)) {
		c := p.Controls[id]
		if !serviceName.MatchString(id) || len(c.Authority) != ed25519.PublicKeySize || len(c.Files) == 0 || strings.TrimSpace(c.Requirement) == "" {
			return fmt.Errorf("invalid control %q", id)
		}
		selected := map[string][]string{}
		for _, pattern := range c.Files {
			found := false
			for name, lines := range files {
				matches, err := path.Match(pattern, name)
				if err != nil {
					return err
				}
				if matches {
					selected[name] = lines
					found = true
				}
			}
			if !found {
				return fmt.Errorf("unmatched control selector %q", pattern)
			}
		}
		scope, err := scopeDigest([]any{id, c, selected})
		if err != nil {
			return err
		}
		item := assessment{Control: id, Scope: scope, State: "missing"}
		if a, ok := byID[id]; ok {
			if !serviceName.MatchString(a.Reference) || !ed25519.Verify(c.Authority, a.message(), a.Signature) {
				return fmt.Errorf("invalid attestation for %s", id)
			}
			switch {
			case a.Scope != item.Scope:
				item.State = "stale"
			case a.Expires <= now.Unix():
				item.State = "expired"
			case a.Verdict == "pass":
				item.State = "attested"
			case a.Verdict == "fail":
				item.State = "retest required"
			default:
				return errors.New("unsupported assessment verdict")
			}
			item.Reference = a.Reference
			item.Expires = a.Expires
		}
		inv.controls = append(inv.controls, item)
		if item.State != "attested" {
			inv.gaps = append(inv.gaps, "control "+id+" "+item.State)
		}
		inv.contextGroup("control "+id, selected, []assignment{
			{"codex", "security-design", "Defensive policy review. Identify the responsible enforcement boundary and possible missing guarantees. Cite only evidence relevant to this requirement: " + c.Requirement},
			{"claude", "security-assurance", "Evaluate whether the supplied implementation and tests actually establish this requirement. Distinguish an asserted guarantee from demonstrated enforcement. No attack instructions: " + c.Requirement},
		})
	}
	return nil
}
func (a attestation) message() []byte {
	return fmt.Appendf(nil, "evals-assessment-v1\n%s\n%s\n%s\n%s\n%d\n", a.Control, a.Scope, a.Reference, a.Verdict, a.Expires)
}
