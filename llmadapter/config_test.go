package llmadapter

import (
	"crynux_as/config"
	"testing"
)

func TestMain(m *testing.M) {
	cfg := &config.AppConfig{}
	cfg.TaskVersions.LLM = "4.1.2"
	cfg.TaskVersions.Image = "4.2.1"
	config.SetConfigForTest(cfg)
	m.Run()
}
