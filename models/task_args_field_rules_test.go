package models

import (
	"strings"
	"testing"
)

func TestValidateTaskArgsFieldRulesSkipsNonImage(t *testing.T) {
	args := `{"model":"org/llm","strength":0.5}`
	if err := ValidateTaskArgsFieldRules(args, TaskTypeLLM, map[string][]string{
		"strength": {"org/llm"},
	}); err != nil {
		t.Fatalf("LLM task should skip field rules: %v", err)
	}
}

func TestValidateTaskArgsFieldRulesRejectsStrengthWithoutImages(t *testing.T) {
	args := `{
		"base_model": {"name": "stabilityai/stable-diffusion-3.5-large"},
		"prompt": "a cat",
		"strength": 0.7
	}`
	err := ValidateTaskArgsFieldRules(args, TaskTypeImage, nil)
	if err == nil {
		t.Fatal("expected strength without images to fail")
	}
	if !strings.Contains(err.Error(), "strength is not allowed when images is omitted or empty") {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(err.Error(), "images is required") {
		t.Fatalf("error must not blame images: %v", err)
	}
}

func TestValidateTaskArgsFieldRulesRejectsStrengthWithEmptyImages(t *testing.T) {
	args := `{
		"base_model": {"name": "stabilityai/stable-diffusion-3.5-large"},
		"prompt": "a cat",
		"images": [],
		"strength": 0
	}`
	err := ValidateTaskArgsFieldRules(args, TaskTypeImage, nil)
	if err == nil {
		t.Fatal("expected strength with empty images to fail")
	}
	if !strings.Contains(err.Error(), "strength is not allowed when images is omitted or empty") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateTaskArgsFieldRulesAllowsStrengthWithImages(t *testing.T) {
	args := `{
		"base_model": {"name": "stabilityai/stable-diffusion-3.5-large"},
		"prompt": "a cat",
		"images": ["data:image/png;base64,abc"],
		"strength": 0.5
	}`
	if err := ValidateTaskArgsFieldRules(args, TaskTypeImage, nil); err != nil {
		t.Fatal(err)
	}
}

func TestValidateTaskArgsFieldRulesAllowsOmittedStrength(t *testing.T) {
	args := `{
		"base_model": {"name": "qwen/qwen-image-2.1-turbo"},
		"prompt": "a cat"
	}`
	if err := ValidateTaskArgsFieldRules(args, TaskTypeImage, map[string][]string{
		"strength": {"qwen/qwen-image-2.1-turbo"},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestValidateTaskArgsFieldRulesRejectsForbiddenNegativePrompt(t *testing.T) {
	args := `{
		"base_model": {"name": "Qwen/Qwen-Image-2.1-Turbo"},
		"prompt": "a cat",
		"negative_prompt": "blurry"
	}`
	err := ValidateTaskArgsFieldRules(args, TaskTypeImage, map[string][]string{
		"negative_prompt": {"qwen/qwen-image-2.1-turbo"},
	})
	if err == nil {
		t.Fatal("expected forbidden negative_prompt to fail")
	}
	if !strings.Contains(err.Error(), "negative_prompt is not supported for model qwen/qwen-image-2.1-turbo") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateTaskArgsFieldRulesAllowsEmptyNegativePrompt(t *testing.T) {
	args := `{
		"base_model": {"name": "qwen/qwen-image-2.1-turbo"},
		"prompt": "a cat",
		"negative_prompt": "   "
	}`
	if err := ValidateTaskArgsFieldRules(args, TaskTypeImage, map[string][]string{
		"negative_prompt": {"qwen/qwen-image-2.1-turbo"},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestValidateTaskArgsFieldRulesRejectsForbiddenStrengthEvenWithImages(t *testing.T) {
	args := `{
		"base_model": {"name": "qwen/qwen-image-2.1"},
		"prompt": "a cat",
		"images": ["data:image/png;base64,abc"],
		"strength": 0.4
	}`
	err := ValidateTaskArgsFieldRules(args, TaskTypeImage, map[string][]string{
		"strength": {"qwen/qwen-image-2.1"},
	})
	if err == nil {
		t.Fatal("expected forbidden strength to fail")
	}
	if !strings.Contains(err.Error(), "strength is not supported for model qwen/qwen-image-2.1") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateTaskArgsFieldRulesNormalizesConfigModelNames(t *testing.T) {
	args := `{
		"base_model": {"name": "black-forest-labs/flux.2-dev"},
		"prompt": "a cat",
		"negative_prompt": "bad"
	}`
	err := ValidateTaskArgsFieldRules(args, TaskTypeImage, map[string][]string{
		"negative_prompt": {"Black-Forest-Labs/FLUX.2-dev"},
	})
	if err == nil {
		t.Fatal("expected case-normalized forbid match to fail")
	}
}
