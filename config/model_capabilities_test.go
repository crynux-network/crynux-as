package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestModelCapabilitiesFile(t *testing.T) {
	cfg := &AppConfig{}
	if err := cfg.LoadModelCapabilities(); err != nil {
		t.Fatal(err)
	}
	cfg.ModelCapabilitiesFile = filepath.Join(t.TempDir(), "models.json")
	if err := cfg.LoadModelCapabilities(); err == nil {
		t.Fatal("missing file accepted")
	}
	for _, data := range []string{`{}`, `{"models":[]}{ }`, `{"models":[{"id":"org/a"}]}`, `{"models":[{"id":"org/a","type":"image"}]}`, `{"models":[{"id":"Org/A","type":"llm"},{"id":"org/a","type":"sd"}]}`, `{"models":[{"id":"","type":"video"}]}`} {
		if err := os.WriteFile(cfg.ModelCapabilitiesFile, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := cfg.LoadModelCapabilities(); err == nil {
			t.Errorf("accepted %s", data)
		}
	}
	if err := os.WriteFile(cfg.ModelCapabilitiesFile, []byte(`{"models":[{"id":"Org/V","type":"video"},{"id":"Org/L","type":"llm"},{"id":"Org/I","type":"sd"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cfg.LoadModelCapabilities(); err != nil {
		t.Fatal(err)
	}
	if cfg.ModelCapabilities["org/v"].Type != "video" || cfg.ModelCapabilities["org/l"].Type != "llm" || cfg.ModelCapabilities["org/i"].Type != "sd" {
		t.Fatal(cfg.ModelCapabilities)
	}
}

func TestConfiguredGenerationModes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "caps.json")
	cfg := AppConfig{ModelCapabilitiesFile: path}
	for _, raw := range []string{
		`{"id":"a/b","type":"llm","generation_modes":["t2v"]}`,
		`{"id":"a/b","type":"video","generation_modes":["t2v","t2v"]}`,
		`{"id":"a/b","type":"video","generation_modes":["ti2v"]}`,
		`{"id":"a/b","type":"video","generation_modes":null}`,
		`{"id":"a//b","type":"video"}`,
		`{"id":"a/b","type":"video","modes":[]}`,
		`{"id":"a/b","type":"sd","components":{}}`,
		`{"id":"a/b","type":"video","quantization_config":null}`,
		`{"id":"a/b","type":"video"},{"id":"A/B","type":"video"}`,
	} {
		if err := os.WriteFile(path, []byte(`{"models":[`+raw+`]}`), 0600); err != nil {
			t.Fatal(err)
		}
		if cfg.LoadModelCapabilities() == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if err := os.WriteFile(path, []byte(`{"models":[{"id":" Org/Clip ","type":"video","generation_modes":["i2v","t2v"]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cfg.LoadModelCapabilities(); err != nil {
		t.Fatal(err)
	}
	if modes := cfg.ModelCapabilities["org/clip"].GenerationModes; len(modes) != 2 || modes[0] != "t2v" || modes[1] != "i2v" {
		t.Fatal(modes)
	}
}

func TestVideoRuleOmittedAndExplicitFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "models.json")
	data := `{"models":[
 {"id":"a/b","type":"video","generation_modes":["t2v"]},
 {"id":"A/B","type":"video","generation_modes":[],"quantization_config":null},
 {"id":"a/b","type":"video","generation_modes":["i2v"],"components":{}}
 ]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := AppConfig{ModelCapabilitiesFile: path}
	if err := cfg.LoadModelCapabilities(); err != nil {
		t.Fatal(err)
	}
	cap := cfg.ModelCapabilities["a/b"]
	if len(cap.VideoRules) != 2 || len(cap.GenerationModes) != 1 {
		t.Fatal(cap)
	}
	a, b := cap.VideoRules[0], cap.VideoRules[1]
	if a.Components != nil || string(a.Quantization) != "null" || len(a.Modes) != 0 || string(b.Components) != "{}" || b.Quantization != nil {
		t.Fatal(cap)
	}
}
