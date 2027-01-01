package mcp

import (
	"context"
	"crynux_as/config"
	"crynux_as/models"
	"crynux_as/relay"
	"crynux_as/service"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

func TestVideoModesInCatalog(t *testing.T) {
	cfg := &config.AppConfig{ModelCapabilities: map[string]config.ModelCapability{
		"org/absent": {Type: "video", GenerationModes: []string{"t2v"}},
	}}
	cfg.LLM.MinCatalogOnDiskNodeCount = 2
	config.SetConfigForTest(cfg)
	t.Cleanup(func() { config.SetConfigForTest(nil); service.ResetModelsCatalogCacheForTest() })
	row := func(id, dtype string, n int) map[string]any {
		return map[string]any{"model_id": id, "model_type": "video", "dtype": dtype, "components": map[string]any{}, "loras": []any{}, "min_vram": 32, "on_disk_node_count": n}
	}
	const quant = `{"quant_method":"bitsandbytes","components_to_quantize":["transformer_ref"],"quant_kwargs":{"load_in_4bit":true}}`
	cfg.ModelCapabilities["org/a"] = config.ModelCapability{Type: "video", GenerationModes: []string{"i2v"}, VideoRules: []config.VideoRule{{Quantization: json.RawMessage(quant), Modes: []string{"r2v"}}}}
	if err := service.InitVideoRules(cfg); err != nil {
		t.Fatal(err)
	}
	ref := row("org/a", "float16", 2)
	ref["quantization_config"] = json.RawMessage(quant)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"message": "success", "data": []any{
			row("Org/A", "float16", 3), ref, row("org/b", "float16", 4), row("org/hidden", "float16", 1),
		}})
	}))
	defer s.Close()
	ctx := context.WithValue(context.Background(), projectContextKey, &models.Project{})
	service.InitLoadedModelsCache(relay.NewClient(s.URL))
	if err := service.RefreshLoadedModels(ctx); err != nil {
		t.Fatal(err)
	}
	if err := service.RefreshModelsCatalog(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if len(service.ListModelsCatalogAll()) != 3 || len(service.ListModelsCatalogByID("Org/A")) != 2 {
		t.Fatal("wrong catalog size")
	}
	var req mcp.CallToolRequest
	req.Params.Arguments = map[string]any{"catalog": "video"}
	res, err := handleListModels(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Data []service.ModelsCatalogVideoItem `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].(mcp.TextContent).Text), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Data) != 3 {
		t.Fatal(result)
	}
	for _, item := range result.Data {
		switch item.ID {
		case "org/a":
			want := "i2v"
			if item.QuantizationConfig != nil {
				want = "r2v"
			}
			if len(item.GenerationModes) != 1 || item.GenerationModes[0] != want {
				t.Fatal(item)
			}
		case "org/b":
			if item.GenerationModes == nil || len(item.GenerationModes) != 0 {
				t.Fatal(item)
			}
		default:
			t.Fatal(item)
		}
	}
}
