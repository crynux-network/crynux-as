package service

import (
	"crynux_as/config"
	"slices"
	"testing"
)

func TestVideoRulePriority(t *testing.T) {
	none := []byte("null")
	empty := []byte("{}")
	for _, reverse := range []bool{false, true} {
		rules := []config.VideoRule{
			{Components: empty, Modes: []string{"i2v"}},
			{Components: empty, Quantization: none, Modes: []string{"r2v"}},
			{Quantization: none, Modes: []string{"i2v"}},
		}
		if reverse {
			slices.Reverse(rules)
		}
		cfg := &config.AppConfig{ModelCapabilities: map[string]config.ModelCapability{"a/b": {Type: "video", GenerationModes: []string{"t2v"}, VideoRules: rules}}}
		config.SetConfigForTest(cfg)
		t.Cleanup(func() { config.SetConfigForTest(nil) })
		if err := InitVideoRules(cfg); err != nil {
			t.Fatal(err)
		}
		for _, tt := range []struct{ c, q, want string }{{"{}", "null", "r2v"}, {"{}", "quant", "i2v"}, {"custom", "null", "i2v"}, {"custom", "quant", "t2v"}} {
			if got := videoModesFor("a/b", tt.c, tt.q); !slices.Equal(got, []string{tt.want}) {
				t.Fatalf("%+v: %v", tt, got)
			}
		}
	}
}

func TestInvalidVideoRules(t *testing.T) {
	for _, rules := range [][]config.VideoRule{
		{{Components: []byte("null")}},
		{{Quantization: []byte("{}")}},
		{{Components: []byte("{}"), Modes: []string{"i2v"}}, {Quantization: []byte("null"), Modes: []string{"t2v"}}},
		{{Components: []byte(`{"vae":{"repo":"A/B","format":"diffusers"}}`)}, {Components: []byte(`{"vae":{"format":"diffusers","repo":"a/b"}}`)}},
	} {
		cfg := &config.AppConfig{ModelCapabilities: map[string]config.ModelCapability{"a/b": {Type: "video", VideoRules: rules}}}
		if err := InitVideoRules(cfg); err == nil {
			t.Fatal(rules)
		}
	}
}
