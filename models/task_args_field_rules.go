package models

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ValidateTaskArgsFieldRules runs Image TaskArgs field checks before Credits
// reservation. Non-Image task types return nil.
//
// Layer 1 (fixed): strength is not allowed when images is omitted or empty.
// Layer 2 (config): fieldForbiddenModels maps TaskArgs field names to forbidden
// normalized base model names. An empty or nil map disables layer 2 only.
func ValidateTaskArgsFieldRules(taskArgsJSON string, taskType TaskType, fieldForbiddenModels map[string][]string) error {
	if taskType != TaskTypeImage {
		return nil
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(taskArgsJSON), &payload); err != nil {
		return fmt.Errorf("task_args must be valid JSON")
	}
	if err := validateImageStrengthRequiresImages(payload); err != nil {
		return err
	}
	return validateImageFieldForbiddenModels(payload, fieldForbiddenModels)
}

func validateImageStrengthRequiresImages(payload map[string]any) error {
	if !taskArgsFieldHasValue(payload, "strength") {
		return nil
	}
	if imageTaskArgsHasNonEmptyImages(payload) {
		return nil
	}
	return fmt.Errorf("strength is not allowed when images is omitted or empty")
}

func validateImageFieldForbiddenModels(payload map[string]any, fieldForbiddenModels map[string][]string) error {
	if len(fieldForbiddenModels) == 0 {
		return nil
	}
	baseModel, err := imageTaskArgsBaseModelName(payload)
	if err != nil {
		return err
	}
	normalizedModel := normalizeTaskArgsRuleModelName(baseModel)
	for field, models := range fieldForbiddenModels {
		if !taskArgsFieldHasValue(payload, field) {
			continue
		}
		for _, name := range models {
			if normalizeTaskArgsRuleModelName(name) == normalizedModel {
				return fmt.Errorf("%s is not supported for model %s", field, normalizedModel)
			}
		}
	}
	return nil
}

func imageTaskArgsBaseModelName(payload map[string]any) (string, error) {
	raw, ok := payload["base_model"]
	if !ok || raw == nil {
		return "", fmt.Errorf("task_args base_model is required")
	}
	switch v := raw.(type) {
	case string:
		name := strings.TrimSpace(v)
		if name == "" {
			return "", fmt.Errorf("task_args base_model is required")
		}
		return name, nil
	case map[string]any:
		name, _ := v["name"].(string)
		name = strings.TrimSpace(name)
		if name == "" {
			return "", fmt.Errorf("task_args base_model is required")
		}
		return name, nil
	default:
		return "", fmt.Errorf("task_args base_model is required")
	}
}

func imageTaskArgsHasNonEmptyImages(payload map[string]any) bool {
	raw, ok := payload["images"]
	if !ok || raw == nil {
		return false
	}
	list, ok := raw.([]any)
	if !ok {
		return false
	}
	return len(list) > 0
}

// taskArgsFieldHasValue follows the create-time rules:
// string fields: non-null and trim-non-empty
// numeric/other scalars: key present and value not null (including 0)
// arrays: non-null and length > 0
func taskArgsFieldHasValue(payload map[string]any, field string) bool {
	raw, ok := payload[field]
	if !ok || raw == nil {
		return false
	}
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v) != ""
	case []any:
		return len(v) > 0
	default:
		return true
	}
}

func normalizeTaskArgsRuleModelName(name string) string {
	if strings.HasPrefix(name, "http://") || strings.HasPrefix(name, "https://") {
		return name
	}
	return strings.ToLower(name)
}
