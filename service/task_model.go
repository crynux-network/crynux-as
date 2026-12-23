package service

import (
	"context"
	"crynux_as/config"
	"crynux_as/llmadapter"
	"crynux_as/service/huggingface"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidBaseModel          = errors.New("invalid base model")
	ErrBaseModelCheckUnavailable = errors.New("base model check temporarily unavailable")
)

var (
	hfClientMu sync.Mutex
	hfClient   *huggingface.Client
)

func getHuggingFaceClient() *huggingface.Client {
	hfClientMu.Lock()
	defer hfClientMu.Unlock()
	if hfClient != nil {
		return hfClient
	}
	cfg := config.GetConfig().HuggingFace
	hfClient = huggingface.NewClient(
		cfg.APIBaseURL,
		time.Duration(cfg.TimeoutSeconds*float64(time.Second)),
		time.Duration(cfg.CacheTTLSeconds*float64(time.Second)),
	)
	return hfClient
}

// SetHuggingFaceClientForTest replaces the Hub client used by ValidateTaskModel.
func SetHuggingFaceClientForTest(client *huggingface.Client) {
	hfClientMu.Lock()
	defer hfClientMu.Unlock()
	hfClient = client
}

// ValidateTaskModel checks the full Relay snapshot before configured types and Hub validation.
func ValidateTaskModel(ctx context.Context, kind huggingface.ModelKind, modelID string) error {
	modelID = llmadapter.NormalizeModelID(modelID)
	if err := llmadapter.ValidateHuggingFaceModelID(modelID); err != nil {
		return errors.Join(ErrInvalidBaseModel, err)
	}
	switch kind {
	case huggingface.ModelKindLLM, huggingface.ModelKindSD, huggingface.ModelKindVideo:
	default:
		return ErrInvalidBaseModel
	}
	if snapshot := loadedModelTypes.Load(); snapshot != nil {
		if types := (*snapshot)[modelID]; len(types) != 0 {
			if slices.Contains(types, string(kind)) {
				return nil
			}
			return fmt.Errorf("%w: %s supports %s, requested %s", ErrInvalidBaseModel, modelID, strings.Join(types, ", "), kind)
		}
	}
	if cfg := config.GetConfig(); cfg != nil {
		if capability, ok := cfg.ModelCapabilities[modelID]; ok && capability.Type != string(kind) {
			return fmt.Errorf("%w: %s supports %s, requested %s", ErrInvalidBaseModel, modelID, capability.Type, kind)
		}
	}

	client := getHuggingFaceClient()
	if err := client.ValidateBaseModel(ctx, kind, modelID); err != nil {
		if errors.Is(err, huggingface.ErrServiceUnavailable) {
			return ErrBaseModelCheckUnavailable
		}
		if errors.Is(err, huggingface.ErrModelNotFound) {
			return errors.Join(ErrInvalidBaseModel, err)
		}
		if strings.TrimSpace(err.Error()) == "" {
			return ErrInvalidBaseModel
		}
		return errors.Join(ErrInvalidBaseModel, err)
	}
	return nil
}
