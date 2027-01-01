package service

import (
	"crynux_as/config"
	"crynux_as/models"
	"fmt"
	"slices"
)

// InitVideoRules normalizes conditions once before the first catalog refresh.
// Empty keys mean unrestricted. Explicit {} and null have nonempty JSON keys.
func InitVideoRules(cfg *config.AppConfig) error {
	for id, cap := range cfg.ModelCapabilities {
		for i := range cap.VideoRules {
			r := &cap.VideoRules[i]
			if err := normalizeVideoRule(r); err != nil {
				return fmt.Errorf("model_capabilities_file: models[%d] (%s): %w", r.Index, id, err)
			}
			for _, prev := range cap.VideoRules[:i] {
				duplicate := prev.ComponentsKey == r.ComponentsKey && prev.QuantizationKey == r.QuantizationKey
				overlap := (prev.ComponentsKey == "" && r.QuantizationKey == "") || (prev.QuantizationKey == "" && r.ComponentsKey == "")
				if duplicate || (overlap && !slices.Equal(prev.Modes, r.Modes)) {
					return fmt.Errorf("model_capabilities_file: conflicting video rules for %s at models[%d] and models[%d]", id, prev.Index, r.Index)
				}
			}
		}
	}
	return nil
}

func normalizeVideoRule(r *config.VideoRule) error {
	if r.Components != nil {
		v, err := decodeOptionalJSON(r.Components)
		if err != nil {
			return err
		}
		if v == nil {
			return fmt.Errorf("components must be an object")
		}
		_, key, err := normalizeTaskArgsComponents(v)
		if err != nil {
			return err
		}
		r.ComponentsKey = key
	}
	if r.Quantization != nil {
		if err := models.ValidateTaskArgsQuantizationCompat(`{"quantization_config":`+string(r.Quantization)+`}`, models.TaskTypeVideo); err != nil {
			return err
		}
		key, err := models.QuantizationConfigKey(r.Quantization)
		if err != nil {
			return err
		}
		r.QuantizationKey = key
	}
	return nil
}

func (m LoadedLLMModel) videoModes() []string {
	return videoModesFor(m.ModelID, m.ComponentsKey, m.QuantizationKey)
}

func videoModesFor(id, components, quant string) []string {
	cap := config.GetConfig().ModelCapabilities[id]
	modes := cap.GenerationModes
	for _, r := range cap.VideoRules {
		if r.ComponentsKey != "" && r.ComponentsKey != components {
			continue
		}
		if r.QuantizationKey != "" && r.QuantizationKey != quant {
			continue
		}
		if r.ComponentsKey != "" && r.QuantizationKey != "" {
			return r.Modes
		}
		modes = r.Modes
	}
	return modes
}
