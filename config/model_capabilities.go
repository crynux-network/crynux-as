package config

import (
	"bytes"
	"crynux_as/internal/modelid"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

type ModelCapability struct {
	Type            string
	GenerationModes []string
	VideoRules      []VideoRule
}

// VideoRule retains omitted fields separately from explicit {} and null.
type VideoRule struct {
	Index                          int
	Components, Quantization       json.RawMessage
	ComponentsKey, QuantizationKey string
	Modes                          []string
}

var videoModes = []string{"t2v", "i2v", "flf2v", "keyframes", "r2v", "v2v", "animate", "a2v"}

// LoadModelCapabilities loads the repository types and video conditions from the configured file.
func (cfg *AppConfig) LoadModelCapabilities() error {
	path := strings.TrimSpace(cfg.ModelCapabilitiesFile)
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read model_capabilities_file: %w", err)
	}
	var file struct {
		Models []struct {
			ID           string          `json:"id"`
			Type         string          `json:"type"`
			Components   json.RawMessage `json:"components"`
			Quantization json.RawMessage `json:"quantization_config"`
			Modes        json.RawMessage `json:"generation_modes"`
		} `json:"models"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return fmt.Errorf("parse model_capabilities_file: %w", err)
	}
	if decoder.Decode(new(any)) != io.EOF || file.Models == nil {
		return fmt.Errorf("model_capabilities_file must contain one object with a models array")
	}
	caps := make(map[string]ModelCapability, len(file.Models))
	for i, row := range file.Models {
		id := strings.ToLower(strings.TrimSpace(row.ID))
		if !modelid.Valid(id) {
			return fmt.Errorf("model_capabilities_file: invalid models[%d].id", i)
		}
		cap, exists := caps[id]
		if exists && (row.Type != "video" || cap.Type != row.Type) {
			return fmt.Errorf("model_capabilities_file: duplicate model %q", id)
		}
		switch row.Type {
		case "llm", "sd", "video":
		default:
			return fmt.Errorf("model_capabilities_file: invalid models[%d].type %q", i, row.Type)
		}
		cap.Type = row.Type
		conditional := row.Components != nil || row.Quantization != nil
		if conditional && (row.Type != "video" || row.Modes == nil) {
			return fmt.Errorf("model_capabilities_file: models[%d] conditions require video generation_modes", i)
		}
		var ordered []string
		if row.Modes != nil {
			var modes []string
			if row.Type != "video" || json.Unmarshal(row.Modes, &modes) != nil || modes == nil {
				return fmt.Errorf("model_capabilities_file: models[%d].generation_modes requires a video model and an array", i)
			}
			for _, mode := range videoModes {
				if slices.Contains(modes, mode) {
					ordered = append(ordered, mode)
				}
			}
			if len(ordered) != len(modes) {
				return fmt.Errorf("model_capabilities_file: unknown or duplicate mode in models[%d].generation_modes", i)
			}
		}
		if conditional {
			cap.VideoRules = append(cap.VideoRules, VideoRule{Index: i, Components: row.Components, Quantization: row.Quantization, Modes: ordered})
		} else {
			if cap.GenerationModes != nil {
				return fmt.Errorf("model_capabilities_file: duplicate model %q", id)
			}
			cap.GenerationModes = append([]string{}, ordered...)
		}
		caps[id] = cap
	}
	cfg.ModelCapabilities = caps
	return nil
}
