package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"strings"
)

// ACP reports non-overlapping input, cache and output counters.
// Reasoning is part of output and must never be added to it again.
type tokens struct {
	Input  int64 `json:"inputTokens"`
	Read   int64 `json:"cachedReadTokens"`
	Write  int64 `json:"cachedWriteTokens"`
	Output int64 `json:"outputTokens"`
	Total  int64 `json:"totalTokens"`
}

func (t tokens) valid() bool {
	if t.Total <= 0 {
		return false
	}
	remaining := t.Total
	for _, n := range []int64{t.Input, t.Read, t.Write, t.Output} {
		if n < 0 || n > remaining {
			return false
		}
		remaining -= n
	}
	return remaining == 0
}

type modelCount struct {
	Model string `json:"model"`
	Count struct {
		Input      int64 `json:"inputTokens"`
		Read       int64 `json:"cachedInputTokens"`
		Write      int64 `json:"cachedWriteTokens"`
		CodexWrite int64 `json:"cacheWriteInputTokens"`
		Output     int64 `json:"outputTokens"`
		Total      int64 `json:"totalTokens"`
	} `json:"token_count"`
}

type cost struct {
	Amount   *float64
	Currency string
}

type event struct {
	Params struct {
		Update struct {
			Kind    string `json:"sessionUpdate"`
			Content struct{ Text string }
			Cost    *cost
		}
	}
	Result struct {
		Stop  string `json:"stopReason"`
		Usage *tokens
		Meta  struct {
			Quota struct {
				Models []modelCount `json:"model_usage"`
			}
		} `json:"_meta"`
	}
}

type attempt struct {
	RequestedModel string `json:"requestedModel,omitempty"`
	Provider, Role string
	Number         int
	Models         map[string]tokens
	USD            *float64
	Error          string
}

// One exec = one turn. Usage updates are snapshots, not additive deltas.
// Only accept the final quota once, even if the stream contains context updates.
func (a *attempt) consume(r io.Reader) (string, error) {
	dec := jsontext.NewDecoder(r)
	var message strings.Builder
	var stop string
	for {
		var ev event
		err := json.UnmarshalDecode(dec, &ev, json.MatchCaseInsensitiveNames(true))
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("invalid ACP stream at byte %d", dec.InputOffset())
		}
		u := ev.Params.Update
		switch u.Kind {
		case "agent_message_chunk":
			if stop != "" {
				return "", fmt.Errorf("review text after terminal event")
			}
			message.WriteString(u.Content.Text)
		case "usage_update":
			if c := u.Cost; c != nil && c.Currency == "USD" && c.Amount != nil && *c.Amount >= 0 {
				a.USD = c.Amount
			}
		}
		res := ev.Result
		if res.Stop == "" {
			continue
		}
		if stop != "" {
			a.Models = nil
			a.USD = nil
			return "", fmt.Errorf("multiple terminal events")
		}
		stop = res.Stop
		models := make(map[string]tokens)
		var accounted tokens
		// Count auxiliary rows only when a row accounts for the terminal total.
		var hasMain bool
		for _, m := range res.Meta.Quota.Models {
			c := m.Count
			t := tokens{c.Input, c.Read, c.Write + c.CodexWrite, c.Output, c.Total}
			if _, dup := models[m.Model]; dup || m.Model == "" || !t.valid() {
				models = nil
				break
			}
			models[m.Model] = t
			accounted.Total += t.Total
			accounted.Output += t.Output
			accounted.Read += t.Read
			accounted.Write += t.Write
			if res.Usage != nil && res.Usage.matches(t) {
				hasMain = true
			}
		}
		if res.Usage != nil && !res.Usage.valid() {
			models = nil
		} else if res.Usage != nil && (models == nil || (!res.Usage.matches(accounted) && !hasMain)) {
			models = map[string]tokens{"unattributed": *res.Usage}
		}
		a.Models = models
	}
	if stop != "end_turn" {
		return "", fmt.Errorf("missing successful terminal event")
	}
	return message.String(), nil
}

// Some terminal records fold all cache traffic into input. Detailed rows
// can refine that split, but they cannot move tokens from input to output.
func (t tokens) matches(rows tokens) bool {
	if t.Total != rows.Total || t.Output != rows.Output {
		return false
	}
	if t.Read == 0 && t.Write == 0 {
		return true
	}
	return t.Read == rows.Read && t.Write == rows.Write
}

type rate struct {
	Input, Read, Write, Output float64
}

// Rates are configured in USD per million tokens, independently of reported cost.
func (r rate) estimate(t tokens) float64 {
	return (float64(t.Input)*r.Input + float64(t.Read)*r.Read + float64(t.Write)*r.Write + float64(t.Output)*r.Output) / 1e6
}

func (a *attempt) consumeBounded(r io.Reader, limit int64) (string, error) {
	stream := &io.LimitedReader{R: r, N: limit + 1}
	text, err := a.consume(stream)
	if stream.N == 0 {
		return "", fmt.Errorf("ACP stream exceeds %d bytes", limit)
	}
	return text, err
}
