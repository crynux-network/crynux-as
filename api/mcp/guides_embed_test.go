package mcp

import (
	"crynux_as/config"
	"strings"
	"testing"
)

func TestGuideVersionsByTaskType(t *testing.T) {
	cfg := &config.AppConfig{}
	cfg.TaskVersions.LLM = "4.1.2"
	cfg.TaskVersions.Image = "4.2.1"
	cfg.TaskVersions.Video = "4.3.0"
	config.SetConfigForTest(cfg)
	t.Cleanup(func() { config.SetConfigForTest(nil) })
	for uri, version := range map[string]string{guideURITaskArgsImage: "4.2.1", guideURITaskArgsLLM: "4.1.2", guideURITaskArgsVideo: "4.3.0"} {
		body, err := readGuideFile(guideFiles[uri])
		if err != nil {
			t.Fatal(err)
		}
		count := strings.Count(body, `"version": "`)
		if count == 0 || strings.Count(body, `"version": "`+version+`"`) != count {
			t.Errorf("incorrect versions in %s", uri)
		}
	}
}
