package llm

import (
	"context"
	"crynux_as/api/tools"
	"crynux_as/config"
	"crynux_as/llmadapter"
	"crynux_as/models"
	"crynux_as/provider"
	"crynux_as/service"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
)

func extractImagesModel(body []byte) string {
	var raw struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(body, &raw)
	return strings.ToLower(strings.TrimSpace(raw.Model))
}

func handleProviderImagesRequest(c *gin.Context, project *models.Project, apiType models.TaskAPIType, body []byte, route service.ProviderModelRoute) {
	canonical, err := provider.ParseCanonicalImagesJSON(body, apiType)
	if err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("invalid_parameter", err.Error()), nil)
		return
	}
	handleProviderImagesCanonical(c, project, apiType, canonical, route)
}

func handleProviderImagesCanonical(c *gin.Context, project *models.Project, apiType models.TaskAPIType, canonical provider.CanonicalImagesRequest, route service.ProviderModelRoute) {
	if route.APIKind != "" && route.APIKind != config.ProviderAPIKindImage {
		tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("unsupported_model"), nil)
		return
	}
	if c.Param("vram_limit") != "" {
		tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("invalid_parameter", "vram_limit is not supported for Provider models"), nil)
		return
	}

	canonical.APIType = apiType
	canonical.Model = route.ModelName

	switch route.ServiceProvider {
	case models.ServiceProviderOpenAI:
		if _, err := provider.ValidateAndBuildOpenAIImagesRequest(canonical); err != nil {
			tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("invalid_parameter", err.Error()), nil)
			return
		}
	case models.ServiceProviderGoogle:
		if _, err := provider.ValidateAndBuildGoogleImagesRequest(canonical); err != nil {
			tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("invalid_parameter", err.Error()), nil)
			return
		}
	default:
		tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("unsupported_model"), nil)
		return
	}

	// Persist the validated OpenAI-shaped body for admission and adapter execute.
	persistBody, err := rebuildProviderImagesBody(canonical)
	if err != nil {
		writeServerError(c)
		return
	}

	appCfg := config.GetConfig()
	inputEstimate, err := service.EstimateProviderInputTokens(route, apiType, persistBody, appCfg.Provider.MaxInputImageBytes)
	if err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("invalid_parameter", err.Error()), nil)
		return
	}
	outputTokens := provider.EstimateProviderImageOutputTokens(
		string(route.ServiceProvider),
		route.ModelName,
		canonical.Quality,
		canonical.Width,
		canonical.Height,
		canonical.N,
	)
	priorityGwei, err := service.ResolveProviderEffectivePriority(project)
	if err != nil {
		log.Errorf("resolve provider priority failed: %v", err)
		writeServerError(c)
		return
	}
	snapshot, credits, err := service.BuildProviderBillingData(project, route, priorityGwei, inputEstimate, outputTokens, nil)
	if err != nil {
		if failure := service.FeeError(err); failure != nil {
			tools.WriteAPIError(c, http.StatusBadRequest, failure, nil)
			return
		}
		log.Errorf("provider image billing estimate failed: %v", err)
		writeServerError(c)
		return
	}
	adjustedPriority, ok := new(big.Int).SetString(snapshot.EffectivePriorityGwei, 10)
	if !ok || adjustedPriority.Sign() <= 0 {
		writeServerError(c)
		return
	}
	queueTimeout := service.ResolveProviderQueueTimeout(canonical.QueueTimeout)
	db := config.GetDB()
	job, err := service.ReserveCreditsAndCreateProviderTaskJob(c.Request.Context(), db, service.CreateProviderTaskJobInput{
		Project:         project,
		APIType:         apiType,
		Route:           route,
		RequestBody:     persistBody,
		PriorityGwei:    adjustedPriority,
		CreditsToLock:   credits,
		QueueTimeout:    queueTimeout,
		BillingSnapshot: snapshot,
	})
	if err != nil {
		if errors.Is(err, service.ErrInsufficientBalance) {
			writePaymentRequired(c)
			return
		}
		log.Errorf("create provider image job failed: %v", err)
		writeServerError(c)
		return
	}

	finalJob, err := service.WaitForTaskJob(c.Request.Context(), db, job.ID, service.ResolveTaskJobWaitTimeout(c.Request.Header))
	if err != nil {
		if errors.Is(err, service.ErrTaskJobWaitTimeout) {
			writeTimeoutError(c)
			return
		}
		if errors.Is(err, context.Canceled) {
			return
		}
		log.Errorf("wait provider image job %d failed: %v", job.ID, err)
		writeServerError(c)
		return
	}
	if finalJob.Status != models.TaskJobStatusCompleted {
		c.JSON(http.StatusInternalServerError, gin.H{"error": service.JobAPIError(0, nil)})
		return
	}
	n := uint64(canonical.N)
	pngs, err := service.ReadImageResultFiles(finalJob.ID, n)
	if err != nil {
		log.Errorf("read provider image results for job %d failed: %v", finalJob.ID, err)
		writeServerError(c)
		return
	}
	created := time.Now().Unix()
	if finalJob.CompletedAt != nil {
		created = finalJob.CompletedAt.Unix()
	}
	outputFormat := canonical.OutputFormat
	if outputFormat == "" {
		outputFormat = "png"
	}
	var meta struct {
		OutputFormat string `json:"output_format"`
		Size         string `json:"size"`
		Quality      string `json:"quality"`
	}
	if finalJob.FormattedResultJSON != nil {
		_ = json.Unmarshal([]byte(*finalJob.FormattedResultJSON), &meta)
	}
	if meta.OutputFormat != "" {
		outputFormat = meta.OutputFormat
	}
	echoSize := canonical.EchoSize
	if meta.Size != "" {
		echoSize = meta.Size
	}
	echoQuality := canonical.Quality
	if meta.Quality != "" {
		echoQuality = meta.Quality
	}
	responseBytes, err := formatProviderImagesResponse(created, echoSize, echoQuality, outputFormat, pngs)
	if err != nil {
		writeServerError(c)
		return
	}
	c.Data(http.StatusOK, "application/json", responseBytes)
}

func rebuildProviderImagesBody(req provider.CanonicalImagesRequest) ([]byte, error) {
	body := map[string]any{
		"model":  req.Model,
		"prompt": req.Prompt,
		"n":      req.N,
		"size":   req.EchoSize,
	}
	if req.Quality != "" {
		body["quality"] = req.Quality
	}
	if req.OutputFormat != "" {
		body["output_format"] = req.OutputFormat
	}
	if req.OutputCompression != nil {
		body["output_compression"] = *req.OutputCompression
	}
	if req.Background != "" {
		body["background"] = req.Background
	}
	if req.Moderation != "" {
		body["moderation"] = req.Moderation
	}
	if req.InputFidelity != "" {
		body["input_fidelity"] = req.InputFidelity
	}
	if req.QueueTimeout != nil {
		body["queue_timeout"] = *req.QueueTimeout
	}
	if req.APIType == models.TaskAPITypeImagesEdits {
		images := make([]map[string]string, 0, len(req.Images))
		for _, img := range req.Images {
			images = append(images, map[string]string{"image_url": img.DataURL})
		}
		body["images"] = images
		if req.Mask != nil {
			body["mask"] = map[string]string{"image_url": req.Mask.DataURL}
		}
		if req.Markup != nil {
			body["markup"] = map[string]string{"image_url": req.Markup.DataURL}
		}
	}
	return json.Marshal(body)
}

func formatProviderImagesResponse(created int64, size, quality, outputFormat string, images [][]byte) ([]byte, error) {
	data := make([]llmadapter.ImagesGenerationsDatum, 0, len(images))
	for _, img := range images {
		data = append(data, llmadapter.ImagesGenerationsDatum{B64JSON: base64.StdEncoding.EncodeToString(img)})
	}
	resp := llmadapter.ImagesGenerationsResponse{
		Created:      created,
		Data:         data,
		Size:         size,
		Quality:      quality,
		OutputFormat: outputFormat,
	}
	return json.Marshal(resp)
}
