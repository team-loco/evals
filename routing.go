package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

// The local policy preserves both review seats. Only the runtime binding
// changes, including for paired experiments and calibration challenges.
type codexModels struct {
	Primary   string `json:"primary"`
	Secondary string `json:"secondary"`
}

func loadRouting(required bool) (codexModels, error) {
	var models codexModels
	home, err := os.UserHomeDir()
	if err != nil {
		return models, err
	}
	path := filepath.Join(home, ".config", "team-loco", "evals", "codex.json")
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) && !required {
		return models, nil
	} else if err != nil {
		return models, err
	}
	if err := readOperatorInput(path, &models); err != nil {
		return models, err
	}
	id := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	valid := func(name string) bool { return name != "unattributed" && id.MatchString(name) }
	if models.Primary == models.Secondary || !valid(models.Primary) || !valid(models.Secondary) {
		return models, errors.New("codex.json requires distinct primary and secondary model IDs")
	}
	return models, nil
}

func (m codexModels) reviewer(slot string) string {
	if m.Primary == "" {
		return slot
	}
	switch slot {
	case "claude":
		return "codex:" + m.Secondary
	case "codex":
		return "codex:" + m.Primary
	default:
		return slot // Already bound challenger.
	}
}

func (m codexModels) other(reviewer string) string {
	if reviewer == m.reviewer("codex") {
		return m.reviewer("claude")
	}
	return m.reviewer("codex")
}
