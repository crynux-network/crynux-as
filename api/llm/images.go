package llm

import (
	"bytes"
	"context"
	"crynux_as/api/llm/vramlimit"
	"crynux_as/api/tools"
	"crynux_as/config"
	"crynux_as/llmadapter"
	"crynux_as/models"
	"crynux_as/provider"
	"crynux_as/relay"
	"crynux_as/service"
	"crynux_as/service/huggingface"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
)

const imagesWeiPerGwei = int64(1_000_000_000)

func ImagesGenerations(c *gin.Context) {
	project := GetProject(c)
	if project == nil {
		writeAuthError(c, "invalid_credentials")
		return
	}
	apiType := models.TaskAPITypeImagesGenerations

	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		writeRequestBodyReadError(c, err)
		return
	}
	if model := extractImagesModel(body); model != "" {
		if route, ok := service.LookupProviderModel(model); ok {
			handleProviderImagesRequest(c, project, apiType, body, route)
			return
		}
	}

	req, err := llmadapter.ParseImagesGenerationsRequest(body)
	if err != nil {
		writeLLMAdapterError(c, err)
		return
	}

	taskArgsJSON, err := llmadapter.BuildImagesGenerationsTaskArgs(req)
	if err != nil {
		writeServerError(c)
		return
	}
	taskArgsJSON, billedVram, err := service.ApplyImageExecutionToTaskArgsJSON(taskArgsJSON, req.Model)
	if err != nil {
		if errors.Is(err, service.ErrInvalidExecutionConfig) {
			tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("invalid_parameter", err.Error()), nil)
			return
		}
		tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("internal_server_error"), nil)
		return
	}
	userVram, err := vramlimit.ResolveUserVramLimit(req.VramLimit, c.Param("vram_limit"))
	if err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("invalid_parameter", err.Error()), nil)
		return
	}
	if userVram != nil {
		billedVram = *userVram
	}
	if err := models.ValidateTaskArgsQuantizationCompat(taskArgsJSON, models.TaskTypeImage); err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("task_args_invalid", err.Error()), nil)
		return
	}
	if err := models.ValidateCrynuxTaskArgsSize(taskArgsJSON, config.GetConfig().LLM.MaxCrynuxTaskArgsBytes); err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("request_too_large"), nil)
		return
	}
	if validationErr, err := models.ValidateTaskArgsJsonStr(taskArgsJSON, models.TaskTypeImage); err != nil {
		log.Errorf("Validate image task args for project %d failed: %v", project.ID, err)
		writeServerError(c)
		return
	} else if validationErr != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("task_args_invalid", validationErr.Error()), nil)
		return
	}

	if err := service.ValidateTaskModel(c.Request.Context(), huggingface.ModelKindSD, req.Model); err != nil {
		writeTaskModelValidationError(c, err)
		return
	}

	dtype, quantConfig := imageExecutionFromTaskArgs(taskArgsJSON)
	priorityGwei, err := service.ResolveEffectivePriorityGwei(project)
	if err != nil {
		log.Errorf("Resolve effective priority failed for project %d: %v", project.ID, err)
		writeServerError(c)
		return
	}
	minVram := billedVram
	estimate, err := service.EstimateImageTaskFee(c.Request.Context(), service.CalcImageTaskFeeInput{
		Project:  project,
		TaskArgs: taskArgsJSON,
		Query: relay.ExecutionTimeQuery{
			Model:              req.Model,
			Dtype:              dtype,
			QuantizationConfig: quantConfig,
			MinVRAM:            &minVram,
		},
		PriorityGwei:  priorityGwei,
		EffectiveVram: billedVram,
	})
	if err != nil {
		if failure := service.FeeError(err); failure != nil {
			tools.WriteAPIError(c, http.StatusBadRequest, failure, nil)
			return
		}
		log.Errorf("Image task fee estimation failed for project %d model %s: %v", project.ID, req.Model, err)
		writeServerError(c)
		return
	}
	priorityGwei = estimate.PriorityGwei

	taskFeeWei := new(big.Int).Mul(estimate.TaskFeeGwei, big.NewInt(imagesWeiPerGwei))
	db := config.GetDB()
	job, err := service.ReserveCreditsAndCreateRawTaskJob(c.Request.Context(), db, service.CreateRawTaskJobInput{
		Project:           project,
		TaskType:          models.TaskTypeImage,
		APIType:           apiType,
		Model:             req.Model,
		TaskArgsJSON:      taskArgsJSON,
		MinVram:           &minVram,
		PriorityGwei:      priorityGwei,
		BilledVram:        billedVram,
		TaskFeeWei:        taskFeeWei,
		SettlementCredits: estimate.Credits,
		CreditsToLock:     estimate.Credits,
		QueueTimeout:      req.QueueTimeout,
	})
	if err != nil {
		if errors.Is(err, service.ErrInsufficientBalance) {
			tools.WriteAPIError(c, http.StatusPaymentRequired, service.RequestError("insufficient_credits"), nil)
			return
		}
		log.Errorf("Create images generations job failed for project %d: %v", project.ID, err)
		writeServerError(c)
		return
	}

	if !service.CrynuxImageTaskArgsReady(taskArgsJSON) {
		writeModelNotReadyError(c, nil)
		return
	}

	finalJob, err := service.WaitForTaskJob(c.Request.Context(), db, job.ID, service.ResolveTaskJobWaitTimeout(c.Request.Header))
	if err != nil {
		if errors.Is(err, service.ErrTaskJobWaitTimeout) {
			tools.WriteAPIError(c, http.StatusGatewayTimeout, service.RequestError("timeout"), nil)
			return
		}
		if errors.Is(err, context.Canceled) {
			return
		}
		log.Errorf("Wait for images generations job %d failed: %v", job.ID, err)
		writeServerError(c)
		return
	}

	if finalJob.Status == models.TaskJobStatusFailed {
		c.JSON(http.StatusInternalServerError, gin.H{"error": service.JobAPIError(finalJob.AbortReason, finalJob.ErrorMessage)})
		return
	}

	pngs, err := service.ReadImageResultPNGs(finalJob.ID, uint64(req.N))
	if err != nil {
		log.Errorf("Read image results for job %d failed: %v", finalJob.ID, err)
		writeServerError(c)
		return
	}
	created := time.Now().Unix()
	if finalJob.CompletedAt != nil {
		created = finalJob.CompletedAt.Unix()
	}
	responseBytes, err := llmadapter.FormatImagesGenerationsResponse(created, req, pngs)
	if err != nil {
		log.Errorf("Format images generations response for job %d failed: %v", finalJob.ID, err)
		writeServerError(c)
		return
	}
	c.Data(http.StatusOK, "application/json", responseBytes)
}

func ImagesEdits(c *gin.Context) {
	project := GetProject(c)
	if project == nil {
		writeAuthError(c, "invalid_credentials")
		return
	}
	apiType := models.TaskAPITypeImagesEdits

	if strings.HasPrefix(c.ContentType(), "multipart/form-data") {
		if err := c.Request.ParseMultipartForm(8 << 20); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeRequestBodyReadError(c, err)
				return
			}
			tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("invalid_request_body"), nil)
			return
		}
		model := strings.ToLower(strings.TrimSpace(c.Request.FormValue("model")))
		if route, ok := service.LookupProviderModel(model); ok {
			canonical, err := provider.ParseCanonicalImagesMultipart(c.Request.MultipartForm, apiType)
			if err != nil {
				tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("invalid_parameter", err.Error()), nil)
				return
			}
			handleProviderImagesCanonical(c, project, apiType, canonical, route)
			return
		}
		// Multipart already parsed; Crynux path below re-parses from MultipartForm.
	} else {
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			writeRequestBodyReadError(c, err)
			return
		}
		if model := extractImagesModel(body); model != "" {
			if route, ok := service.LookupProviderModel(model); ok {
				handleProviderImagesRequest(c, project, apiType, body, route)
				return
			}
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
	}

	req, _, err := parseImagesEditsRequest(c)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeRequestBodyReadError(c, err)
			return
		}
		writeLLMAdapterError(c, err)
		return
	}

	taskArgsJSON, err := llmadapter.BuildImagesEditsTaskArgs(req)
	if err != nil {
		writeServerError(c)
		return
	}
	taskArgsJSON, billedVram, err := service.ApplyImageExecutionToTaskArgsJSON(taskArgsJSON, req.Model)
	if err != nil {
		if errors.Is(err, service.ErrInvalidExecutionConfig) {
			tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("invalid_parameter", err.Error()), nil)
			return
		}
		tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("internal_server_error"), nil)
		return
	}
	userVram, err := vramlimit.ResolveUserVramLimit(req.VramLimit, c.Param("vram_limit"))
	if err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("invalid_parameter", err.Error()), nil)
		return
	}
	if userVram != nil {
		billedVram = *userVram
	}
	if err := models.ValidateTaskArgsQuantizationCompat(taskArgsJSON, models.TaskTypeImage); err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("task_args_invalid", err.Error()), nil)
		return
	}
	if err := models.ValidateCrynuxTaskArgsSize(taskArgsJSON, config.GetConfig().LLM.MaxCrynuxTaskArgsBytes); err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("request_too_large"), nil)
		return
	}
	if validationErr, err := models.ValidateTaskArgsJsonStr(taskArgsJSON, models.TaskTypeImage); err != nil {
		log.Errorf("Validate image edit task args for project %d failed: %v", project.ID, err)
		writeServerError(c)
		return
	} else if validationErr != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("task_args_invalid", validationErr.Error()), nil)
		return
	}

	if err := service.ValidateTaskModel(c.Request.Context(), huggingface.ModelKindSD, req.Model); err != nil {
		writeTaskModelValidationError(c, err)
		return
	}

	dtype, quantConfig := imageExecutionFromTaskArgs(taskArgsJSON)
	priorityGwei, err := service.ResolveEffectivePriorityGwei(project)
	if err != nil {
		log.Errorf("Resolve effective priority failed for project %d: %v", project.ID, err)
		writeServerError(c)
		return
	}
	minVram := billedVram
	estimate, err := service.EstimateImageTaskFee(c.Request.Context(), service.CalcImageTaskFeeInput{
		Project:  project,
		TaskArgs: taskArgsJSON,
		Query: relay.ExecutionTimeQuery{
			Model:              req.Model,
			Dtype:              dtype,
			QuantizationConfig: quantConfig,
			MinVRAM:            &minVram,
		},
		PriorityGwei:  priorityGwei,
		EffectiveVram: billedVram,
	})
	if err != nil {
		if failure := service.FeeError(err); failure != nil {
			tools.WriteAPIError(c, http.StatusBadRequest, failure, nil)
			return
		}
		log.Errorf("Image edit task fee estimation failed for project %d model %s: %v", project.ID, req.Model, err)
		writeServerError(c)
		return
	}
	priorityGwei = estimate.PriorityGwei

	taskFeeWei := new(big.Int).Mul(estimate.TaskFeeGwei, big.NewInt(imagesWeiPerGwei))
	db := config.GetDB()
	job, err := service.ReserveCreditsAndCreateRawTaskJob(c.Request.Context(), db, service.CreateRawTaskJobInput{
		Project:           project,
		TaskType:          models.TaskTypeImage,
		APIType:           apiType,
		Model:             req.Model,
		TaskArgsJSON:      taskArgsJSON,
		MinVram:           &minVram,
		PriorityGwei:      priorityGwei,
		BilledVram:        billedVram,
		TaskFeeWei:        taskFeeWei,
		SettlementCredits: estimate.Credits,
		CreditsToLock:     estimate.Credits,
		QueueTimeout:      req.QueueTimeout,
	})
	if err != nil {
		if errors.Is(err, service.ErrInsufficientBalance) {
			tools.WriteAPIError(c, http.StatusPaymentRequired, service.RequestError("insufficient_credits"), nil)
			return
		}
		log.Errorf("Create images edits job failed for project %d: %v", project.ID, err)
		writeServerError(c)
		return
	}

	if !service.CrynuxImageTaskArgsReady(taskArgsJSON) {
		writeModelNotReadyError(c, nil)
		return
	}

	finalJob, err := service.WaitForTaskJob(c.Request.Context(), db, job.ID, service.ResolveTaskJobWaitTimeout(c.Request.Header))
	if err != nil {
		if errors.Is(err, service.ErrTaskJobWaitTimeout) {
			tools.WriteAPIError(c, http.StatusGatewayTimeout, service.RequestError("timeout"), nil)
			return
		}
		if errors.Is(err, context.Canceled) {
			return
		}
		log.Errorf("Wait for images edits job %d failed: %v", job.ID, err)
		writeServerError(c)
		return
	}

	if finalJob.Status == models.TaskJobStatusFailed {
		c.JSON(http.StatusInternalServerError, gin.H{"error": service.JobAPIError(finalJob.AbortReason, finalJob.ErrorMessage)})
		return
	}

	pngs, err := service.ReadImageResultPNGs(finalJob.ID, uint64(req.N))
	if err != nil {
		log.Errorf("Read image results for edit job %d failed: %v", finalJob.ID, err)
		writeServerError(c)
		return
	}
	created := time.Now().Unix()
	if finalJob.CompletedAt != nil {
		created = finalJob.CompletedAt.Unix()
	}
	responseBytes, err := llmadapter.FormatImagesEditsResponse(created, req, pngs)
	if err != nil {
		log.Errorf("Format images edits response for job %d failed: %v", finalJob.ID, err)
		writeServerError(c)
		return
	}
	c.Data(http.StatusOK, "application/json", responseBytes)
}

func parseImagesEditsRequest(c *gin.Context) (llmadapter.ImagesEditsRequest, string, error) {
	contentType := c.ContentType()
	switch {
	case strings.HasPrefix(contentType, "multipart/form-data"):
		if err := c.Request.ParseMultipartForm(8 << 20); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return llmadapter.ImagesEditsRequest{}, "", err
			}
			return llmadapter.ImagesEditsRequest{}, "", llmadapter.NewValidationError("", "invalid multipart form")
		}
		req, err := llmadapter.ParseImagesEditsMultipartRequest(c.Request.MultipartForm)
		if err != nil {
			model := ""
			if c.Request.MultipartForm != nil {
				if values := c.Request.MultipartForm.Value["model"]; len(values) > 0 {
					model = llmadapter.NormalizeModelID(values[len(values)-1])
				}
			}
			return llmadapter.ImagesEditsRequest{}, model, err
		}
		return req, req.Model, nil
	case contentType == "" || strings.HasPrefix(contentType, "application/json"):
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return llmadapter.ImagesEditsRequest{}, "", err
			}
			return llmadapter.ImagesEditsRequest{}, "", llmadapter.NewValidationError("", "failed to read request body")
		}
		req, err := llmadapter.ParseImagesEditsJSONRequest(body)
		if err != nil {
			return llmadapter.ImagesEditsRequest{}, extractModelFromBody(body), err
		}
		return req, req.Model, nil
	default:
		return llmadapter.ImagesEditsRequest{}, "", llmadapter.NewValidationError("", "content type must be application/json or multipart/form-data")
	}
}

func imageExecutionFromTaskArgs(taskArgsJSON string) (dtype string, quantConfig any) {
	var payload struct {
		Dtype              string          `json:"dtype"`
		QuantizationConfig json.RawMessage `json:"quantization_config"`
	}
	if err := json.Unmarshal([]byte(taskArgsJSON), &payload); err != nil {
		return "", nil
	}
	if len(bytes.TrimSpace(payload.QuantizationConfig)) == 0 ||
		bytes.Equal(bytes.TrimSpace(payload.QuantizationConfig), []byte("null")) {
		return strings.ToLower(strings.TrimSpace(payload.Dtype)), nil
	}
	return strings.ToLower(strings.TrimSpace(payload.Dtype)), payload.QuantizationConfig
}
