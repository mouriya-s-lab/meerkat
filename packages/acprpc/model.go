package acprpc

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const ModelPrefix = "agy/"

var effortConfigIDs = []string{"thought_level", "thinking_level", "reasoning_effort"}

func IsAgyModel(model string) bool { return strings.HasPrefix(model, ModelPrefix) }

func ParseModel(model string) (modelID, effort string, err error) {
	rest, ok := strings.CutPrefix(model, ModelPrefix)
	if !ok {
		return "", "", fmt.Errorf("model %q is not an %s model", model, ModelPrefix)
	}
	modelID, effort, _ = strings.Cut(rest, ":")
	if modelID == "" || strings.ContainsAny(modelID, " \t/") || strings.ContainsAny(effort, " \t:/") {
		return "", "", fmt.Errorf("model %q is not %s<modelId> or %s<modelId>:<effort>", model, ModelPrefix, ModelPrefix)
	}
	return modelID, effort, nil
}

type configOption struct {
	ID           string
	Category     string
	CurrentValue string
	Values       []string
}

func (o *configOption) has(v string) bool { return o != nil && slices.Contains(o.Values, v) }

func (o *configOption) UnmarshalJSON(b []byte) error {
	var raw struct {
		ID           string            `json:"id"`
		Category     string            `json:"category"`
		CurrentValue json.RawMessage   `json:"currentValue"`
		Options      []json.RawMessage `json:"options"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	o.ID, o.Category = raw.ID, raw.Category
	_ = json.Unmarshal(raw.CurrentValue, &o.CurrentValue)
	o.Values = nil
	var walk func([]json.RawMessage)
	walk = func(opts []json.RawMessage) {
		for _, opt := range opts {
			var v struct {
				Value   *string           `json:"value"`
				Options []json.RawMessage `json:"options"`
			}
			if json.Unmarshal(opt, &v) != nil {
				continue
			}
			if v.Value != nil {
				o.Values = append(o.Values, *v.Value)
			}
			walk(v.Options)
		}
	}
	walk(raw.Options)
	return nil
}

type availableModel struct {
	ModelID string `json:"modelId"`
}

type sessionModels struct {
	CurrentModelID  string           `json:"currentModelId"`
	AvailableModels []availableModel `json:"availableModels"`
}

func (m *sessionModels) has(id string) bool {
	return m != nil && slices.ContainsFunc(m.AvailableModels, func(a availableModel) bool { return a.ModelID == id })
}

type sessionSetup struct {
	Models        *sessionModels `json:"models"`
	ConfigOptions []configOption `json:"configOptions"`
}

func findOption(opts []configOption, ids ...string) *configOption {
	for _, id := range ids {
		for i := range opts {
			if opts[i].ID == id || opts[i].Category == id {
				return &opts[i]
			}
		}
	}
	return nil
}

type modelSetter struct {
	conn      *conn
	sessionID string
	options   []configOption
}

func (s *modelSetter) set(ctx context.Context, opt *configOption, value string) error {
	if opt.CurrentValue == value {
		return nil
	}
	var res struct {
		ConfigOptions []configOption `json:"configOptions"`
	}
	if err := s.conn.Call(ctx, "session/set_config_option", map[string]any{"sessionId": s.sessionID, "configId": opt.ID, "value": value}, &res); err != nil {
		return fmt.Errorf("set agy %s to %s: %w", opt.ID, value, err)
	}
	if res.ConfigOptions != nil {
		s.options = res.ConfigOptions
	} else {
		opt.CurrentValue = value
	}
	return nil
}

func applyModel(ctx context.Context, c *conn, sessionID string, setup sessionSetup, modelID, effort string) (string, error) {
	s := &modelSetter{conn: c, sessionID: sessionID, options: setup.ConfigOptions}
	suffixed := modelID
	if effort != "" {
		suffixed = modelID + "-" + effort
	}
	if model := findOption(s.options, "model"); model.has(modelID) {
		if err := s.set(ctx, model, modelID); err != nil {
			return "", err
		}
		if effort == "" {
			return modelID, nil
		}
		if level := findOption(s.options, effortConfigIDs...); level.has(effort) {
			return modelID, s.set(ctx, level, effort)
		}
		if model := findOption(s.options, "model"); model.has(suffixed) {
			return suffixed, s.set(ctx, model, suffixed)
		}
		return "", fmt.Errorf("agy model %s has no %s effort option", modelID, effort)
	}
	if model := findOption(s.options, "model"); effort != "" && model.has(suffixed) {
		return suffixed, s.set(ctx, model, suffixed)
	}
	if setup.Models.has(suffixed) {
		if setup.Models.CurrentModelID == suffixed {
			return suffixed, nil
		}
		if err := c.Call(ctx, "session/set_model", map[string]any{"sessionId": sessionID, "modelId": suffixed}, nil); err != nil {
			return "", fmt.Errorf("set agy model %s: %w", suffixed, err)
		}
		return suffixed, nil
	}
	return "", fmt.Errorf("agy model %s is not offered by this agy (models %v)", suffixed, available(setup))
}

func available(setup sessionSetup) []string {
	var out []string
	if model := findOption(setup.ConfigOptions, "model"); model != nil {
		out = append(out, model.Values...)
	}
	if setup.Models != nil {
		for _, m := range setup.Models.AvailableModels {
			if !slices.Contains(out, m.ModelID) {
				out = append(out, m.ModelID)
			}
		}
	}
	return out
}
