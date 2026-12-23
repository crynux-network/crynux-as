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
}

var videoModes = []string{"t2v", "i2v", "flf2v", "keyframes", "r2v", "v2v", "animate", "a2v"}

func (cfg *AppConfig) loadModelCapabilities() error {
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
			ID    string          `json:"id"`
			Type  string          `json:"type"`
			Modes json.RawMessage `json:"generation_modes"`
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
		if _, ok := caps[id]; ok {
			return fmt.Errorf("model_capabilities_file: duplicate model %q", id)
		}
		switch row.Type {
		case "llm", "sd", "video":
		default:
			return fmt.Errorf("model_capabilities_file: invalid models[%d].type %q", i, row.Type)
		}
		cap := ModelCapability{Type: row.Type}
		if row.Modes != nil {
			var modes []string
			if row.Type != "video" || json.Unmarshal(row.Modes, &modes) != nil || len(modes) == 0 {
				return fmt.Errorf("model_capabilities_file: models[%d].generation_modes requires a video model and a nonempty array", i)
			}
			for _, mode := range videoModes {
				if slices.Contains(modes, mode) {
					cap.GenerationModes = append(cap.GenerationModes, mode)
				}
			}
			if len(cap.GenerationModes) != len(modes) {
				return fmt.Errorf("model_capabilities_file: unknown or duplicate mode in models[%d].generation_modes", i)
			}
		}
		caps[id] = cap
	}
	cfg.ModelCapabilities = caps
	return nil
}
