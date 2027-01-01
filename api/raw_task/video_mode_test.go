package raw_task

import (
	"context"
	"crynux_as/config"
	"crynux_as/models"
	"crynux_as/service"
	"encoding/json"
	"math/big"
	"net/http"
	"strings"
	"testing"
)

func TestVideoInputMode(t *testing.T) {
	for _, tc := range []struct{ args, mode string }{
		{`{"prompt":"x","image":null,"keyframes":[],"references":[]}`, "t2v"},
		{`{"image":"x"}`, "i2v"},
		{`{"image":"x","last_image":"y"}`, "flf2v"},
		{`{"keyframes":[{"image":"x","frame_index":0}]}`, "keyframes"},
		{`{"image":"x","audio":"y"}`, "a2v"},
		{`{"references":[{"type":"image","data":"x"}],"audio":"y"}`, "r2v"},
		{`{"video":"x","mask_video":"y","image":"z"}`, "v2v"},
		{`{"animate":{"mode":"replace","background_video":"x"},"video":"x","mask_video":"y"}`, "animate"},
		{`{"image":"x","keyframes":[{"image":"x","frame_index":0}]}`, ""},
		{`{"audio":"x","prompt":"x"}`, ""},
		{`{"references":[{"type":"audio","data":"x"}]}`, ""},
		{`{"animate":{"mode":"replace"},"mask_video":"y"}`, ""},
		{`{"animate":{"mode":"replace","background_video":"x"}}`, ""},
		{`{"mask_video":"x","prompt":"x"}`, ""},
		{`{"prompt":" "}`, ""},
	} {
		got, err := videoInputMode(tc.args)
		if got != tc.mode || (err != nil) != (tc.mode == "") {
			t.Errorf("%s: got %q, %v", tc.args, got, err)
		}
	}
}

func TestVideoModeBeforeBilling(t *testing.T) {
	db := setupRawCreateRejectDB(t)
	setupRawPrepareEnv(t, []map[string]any{testVideoLoadedRow("org/video", "float16", 32, 2)})
	config.GetConfig().ModelCapabilities = map[string]config.ModelCapability{"org/video": {Type: "video", GenerationModes: []string{"i2v"}}}
	user := models.User{Address: "test-video"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.CreditAccount{UserID: user.ID, Balance: models.BigInt{Int: *big.NewInt(1000000000)}}).Error; err != nil {
		t.Fatal(err)
	}
	p := testRawImageProject()
	p.UserID = user.ID
	if err := db.Create(p).Error; err != nil {
		t.Fatal(err)
	}
	kind := models.TaskTypeVideo
	req := CreateTaskRequest{TaskType: &kind, TaskArgs: `{"base_model":{"name":"Org/Video"},"prompt":"test","task_config":{"width":832,"height":480,"steps":10,"num_frames":33}}`}
	ctx := context.Background()
	const mismatch = "does not support t2v"
	if _, err := EstimateForProject(ctx, p, req); err == nil || !strings.Contains(err.Error(), mismatch) {
		t.Fatalf("estimate: %v", err)
	}
	out, err := CreateForProject(ctx, p, req)
	if err != nil || out.HTTPStatusHint != http.StatusBadRequest || out.Failure == nil || !strings.Contains(out.Failure.Message, mismatch) {
		t.Fatalf("create: %+v, %v", out, err)
	}
	var count int64
	if err := db.Model(&models.TaskJob{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("jobs: %d %v", count, err)
	}
	var account models.CreditAccount
	if err := db.First(&account).Error; err != nil || account.Locked.Int.Sign() != 0 {
		t.Fatalf("held: %+v %v", account, err)
	}
	good := req
	good.TaskArgs = strings.Replace(req.TaskArgs, `"prompt"`, `"image":"data:image/png;base64,eA==","prompt"`, 1)
	items, hadErr, err := BatchCreateForProject(ctx, p, []CreateTaskRequest{req, good})
	if err != nil || !hadErr || len(items) != 2 || items[0].ClientTaskID != nil || items[0].Error == nil || *items[0].Error != *out.Failure || items[0].Error.Code != "task_args_invalid" || !strings.Contains(items[0].Error.Message, mismatch) || items[1].ClientTask == nil {
		t.Fatalf("batch: %+v %v", items, err)
	}
	if err := db.Model(&models.TaskJob{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("jobs: %d %v", count, err)
	}
}

func TestVideoModeByQuantization(t *testing.T) {
	const id = "minimaxai/minimax-h3"
	cfg := &config.AppConfig{ModelCapabilitiesFile: "../../config/model_capabilities.example.json"}
	if err := cfg.LoadModelCapabilities(); err != nil {
		t.Fatal(err)
	}
	if err := service.InitVideoRules(cfg); err != nil {
		t.Fatal(err)
	}
	rules := cfg.ModelCapabilities[id].VideoRules
	if len(rules) != 2 {
		t.Fatal(rules)
	}
	ordinary, ref := testVideoLoadedRow(id, "bfloat16", 96, 3), testVideoLoadedRow(id, "bfloat16", 80, 3)
	ordinary["quantization_config"] = rules[0].Quantization
	ref["quantization_config"] = rules[1].Quantization
	setupRawPrepareEnv(t, []map[string]any{ref, ordinary})
	config.GetConfig().ModelCapabilities = cfg.ModelCapabilities
	kind := models.TaskTypeVideo
	const image = `"data:image/png;base64,eA=="`
	for mode, media := range map[string]string{
		"t2v":   "",
		"i2v":   `,"image":` + image,
		"flf2v": `,"image":` + image + `,"last_image":` + image,
		"r2v":   `,"references":[{"type":"image","data":` + image + `}]`,
	} {
		base := `{"base_model":{"name":"MiniMaxAI/MiniMax-H3"},"prompt":"test","task_config":{"width":832,"height":480,"steps":10,"num_frames":124}` + media
		for i, q := range []string{string(rules[0].Quantization), string(rules[1].Quantization), "null", ""} {
			args := base
			if q != "" {
				args += `,"dtype":"bfloat16","quantization_config":` + q
			}
			req := CreateTaskRequest{TaskType: &kind, TaskArgs: args + "}"}
			result, err := prepareTask(context.Background(), testRawImageProject(), req)
			if i < 2 && ((mode == "r2v") != (i == 1)) {
				if err == nil || !strings.Contains(err.Error(), "does not support "+mode) {
					t.Fatalf("%s rule %d: %v", mode, i, err)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s rule %d: %v", mode, i, err)
			}
			var payload struct {
				Quant json.RawMessage `json:"quantization_config"`
			}
			if err := json.Unmarshal([]byte(result.taskArgs), &payload); err != nil {
				t.Fatal(err)
			}
			if i == 2 {
				if string(payload.Quant) != "null" {
					t.Fatal(string(payload.Quant))
				}
			} else if strings.Contains(string(payload.Quant), "transformer_ref") != (mode == "r2v") || !strings.Contains(string(payload.Quant), "transformer") {
				t.Fatalf("%s: %s", mode, payload.Quant)
			}
		}
	}
}
