package llm

import (
	"context"
	"crynux_as/api/llm/vramlimit"
	"crynux_as/api/tools"
	"crynux_as/config"
	"crynux_as/llmadapter"
	"crynux_as/models"
	"crynux_as/relay"
	"crynux_as/service"
	"crynux_as/service/huggingface"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
)

type parsedTaskJobRequest struct {
	model               string
	stream              bool
	background          bool
	vramLimit           *uint64
	queueTimeout        *uint64
	maxTokens           *int
	maxCompletionTokens *int
	taskArgsJSON        string
	streamIncludeUsage  bool
	hasDtype            bool
	dtype               string
	quantizationConfig  any
}

func handleTaskJobRequest(c *gin.Context, apiType models.TaskAPIType) {
	project := GetProject(c)
	if project == nil {
		writeAuthError(c, "invalid_credentials")
		return
	}
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		writeRequestBodyReadError(c, err)
		return
	}

	appCfg := config.GetConfig()
	parsed, err := parseTaskJobRequest(body, apiType, int(appCfg.LLM.DefaultMaxTokens))
	if err != nil {
		writeLLMAdapterError(c, err)
		return
	}

	if route, ok := service.LookupProviderModel(parsed.model); ok {
		handleProviderTaskJobRequest(c, project, apiType, body, parsed, route)
		return
	}

	if parsed.hasDtype {
		concrete, parseErr := models.ParseConcreteDType(parsed.dtype)
		if parseErr != nil {
			tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("invalid_parameter", parseErr.Error()), nil)
			return
		}
		parsed.dtype = string(concrete)
	}

	execution := service.ResolveLLMModelExecution(parsed.model, parsed.dtype, parsed.quantizationConfig)
	taskArgsJSON, err := service.ApplyLLMExecutionToTaskArgsJSON(parsed.taskArgsJSON, execution)
	if err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("internal_server_error"), nil)
		return
	}
	parsed.taskArgsJSON = taskArgsJSON
	if err := models.ValidateTaskArgsQuantizationCompat(parsed.taskArgsJSON, models.TaskTypeLLM); err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("task_args_invalid", err.Error()), nil)
		return
	}
	if err := models.ValidateCrynuxTaskArgsSize(parsed.taskArgsJSON, appCfg.LLM.MaxCrynuxTaskArgsBytes); err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("request_too_large"), nil)
		return
	}

	userVram, err := vramlimit.ResolveUserVramLimit(parsed.vramLimit, c.Param("vram_limit"))
	if err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("invalid_parameter", err.Error()), nil)
		return
	}
	effectiveVram := execution.MinVRAM
	if userVram != nil {
		effectiveVram = *userVram
	}

	if err := service.ValidateTaskModel(
		c.Request.Context(),
		huggingface.ModelKindLLM,
		parsed.model,
	); err != nil {
		writeTaskModelValidationError(c, err)
		return
	}

	db := config.GetDB()

	estPrompt := estimatePromptTokens(body, apiType)
	maxCompletion := service.ResolveMaxCompletionTokens(parsed.maxTokens, parsed.maxCompletionTokens, appCfg.LLM.DefaultMaxTokens)
	priorityGwei, err := service.ResolveEffectivePriorityGwei(project)
	if err != nil {
		log.Errorf("Resolve effective priority failed for project %d: %v", project.ID, err)
		writeServerError(c)
		return
	}
	query := relay.ExecutionTimeQuery{
		Model:              parsed.model,
		Dtype:              string(execution.Dtype),
		QuantizationConfig: execution.QuantizationConfig,
		MinVRAM:            &effectiveVram,
	}
	taskFee, err := service.EstimateLLMTaskFeeWithQuery(
		c.Request.Context(),
		project,
		query,
		effectiveVram,
		priorityGwei,
		estPrompt,
		maxCompletion,
	)
	if err != nil {
		if failure := service.FeeError(err); failure != nil {
			tools.WriteAPIError(c, http.StatusBadRequest, failure, nil)
			return
		}
		log.Errorf("Task fee estimation failed for project %d model %s: %v", project.ID, parsed.model, err)
		writeServerError(c)
		return
	}
	priorityGwei = taskFee.PriorityGwei

	if err := service.ValidateOptionalQueueTimeout(parsed.queueTimeout); err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("invalid_queue_timeout"), nil)
		return
	}

	jobInput := service.CreateTaskJobInput{
		Project:               project,
		APIType:               apiType,
		Model:                 parsed.model,
		BilledVram:            effectiveVram,
		Background:            parsed.background,
		Stream:                parsed.stream,
		RequestBody:           body,
		TaskArgsJSON:          parsed.taskArgsJSON,
		PriorityGwei:          priorityGwei,
		TaskFeeGwei:           taskFee.TaskFeeGwei,
		MedianPriorityGwei:    taskFee.MedianPriorityGwei,
		EstimatedNodeSeconds:  float64Ptr(taskFee.EstimatedNodeSeconds),
		VramWeight:            float64Ptr(taskFee.VramWeight),
		ConstantSeconds:       float64Ptr(taskFee.ConstantSeconds),
		SecondsPerInputToken:  float64Ptr(taskFee.SecondsPerInputToken),
		SecondsPerOutputToken: float64Ptr(taskFee.SecondsPerOutputToken),
		CreditsToLock:         taskFee.Credits,
		QueueTimeout:          parsed.queueTimeout,
	}

	job, err := service.ReserveCreditsAndCreateTaskJob(c.Request.Context(), db, jobInput)
	if err != nil {
		if errors.Is(err, service.ErrInsufficientBalance) {
			tools.WriteAPIError(c, http.StatusPaymentRequired, service.RequestError("insufficient_credits"), nil)
			return
		}
		log.Errorf("Create LLM job failed for project %d: %v", project.ID, err)
		writeServerError(c)
		return
	}

	if !service.CrynuxLLMModelReady(parsed.model) {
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
		log.Errorf("Wait for LLM job %d failed: %v", job.ID, err)
		writeServerError(c)
		return
	}

	if finalJob.Status == models.TaskJobStatusFailed {
		c.JSON(http.StatusInternalServerError, gin.H{"error": service.JobAPIError(finalJob.AbortReason, finalJob.ErrorMessage)})
		return
	}

	writeCompletedTaskJobResponse(c, finalJob, parsed.streamIncludeUsage)
}

func parseTaskJobRequest(body []byte, apiType models.TaskAPIType, defaultMaxTokens int) (parsedTaskJobRequest, error) {
	switch apiType {
	case models.TaskAPITypeChatCompletions:
		taskArgsJSON, meta, err := llmadapter.BuildChatCompletionsTaskArgs(body, defaultMaxTokens)
		if err != nil {
			return parsedTaskJobRequest{}, err
		}
		includeUsage := false
		if meta.StreamOptions != nil {
			includeUsage = meta.StreamOptions.IncludeUsage
		}
		return parsedTaskJobRequest{
			model:               meta.Model,
			stream:              meta.Stream,
			vramLimit:           meta.VramLimit,
			queueTimeout:        meta.QueueTimeout,
			maxTokens:           meta.MaxTokens,
			maxCompletionTokens: meta.MaxCompletionTokens,
			taskArgsJSON:        taskArgsJSON,
			streamIncludeUsage:  includeUsage,
			hasDtype:            meta.HasDtype,
			dtype:               meta.Dtype,
			quantizationConfig:  meta.QuantizationConfig,
		}, nil
	case models.TaskAPITypeCompletions:
		taskArgsJSON, meta, err := llmadapter.BuildCompletionsTaskArgs(body, defaultMaxTokens)
		if err != nil {
			return parsedTaskJobRequest{}, err
		}
		includeUsage := false
		if meta.StreamOptions != nil {
			includeUsage = meta.StreamOptions.IncludeUsage
		}
		return parsedTaskJobRequest{
			model:               meta.Model,
			stream:              meta.Stream,
			vramLimit:           meta.VramLimit,
			queueTimeout:        meta.QueueTimeout,
			maxTokens:           meta.MaxTokens,
			maxCompletionTokens: meta.MaxCompletionTokens,
			taskArgsJSON:        taskArgsJSON,
			streamIncludeUsage:  includeUsage,
			hasDtype:            meta.HasDtype,
			dtype:               meta.Dtype,
			quantizationConfig:  meta.QuantizationConfig,
		}, nil
	default:
		return parsedTaskJobRequest{}, errors.New("unsupported api type")
	}
}

func estimatePromptTokens(body []byte, apiType models.TaskAPIType) uint64 {
	switch apiType {
	case models.TaskAPITypeChatCompletions:
		return service.EstimatePromptTokensFromChatBody(body)
	case models.TaskAPITypeCompletions:
		return service.EstimatePromptTokensFromCompletionsBody(body)
	default:
		return 1
	}
}

func writeCompletedTaskJobResponse(c *gin.Context, job *models.TaskJob, streamIncludeUsage bool) {
	if job.FormattedResultJSON == nil {
		writeServerError(c)
		return
	}
	responseBytes := []byte(*job.FormattedResultJSON)

	switch job.APIType {
	case models.TaskAPITypeChatCompletions:
		if job.Stream {
			if err := llmadapter.StreamChatCompletions(c, responseBytes, streamIncludeUsage); err != nil {
				log.Errorf("stream chat completion for job %d failed: %v", job.ID, err)
			}
			return
		}
	case models.TaskAPITypeCompletions:
		if job.Stream {
			if err := llmadapter.StreamCompletions(c, responseBytes, streamIncludeUsage); err != nil {
				log.Errorf("stream completion for job %d failed: %v", job.ID, err)
			}
			return
		}
	}

	c.Data(http.StatusOK, "application/json", responseBytes)
}

func writeLLMAdapterError(c *gin.Context, err error) {
	failure := service.AdapterError(err)
	if failure.Type == "server_error" {
		log.Errorf("Request adaptation failed: %v", err)
	}
	tools.WriteAPIError(c, http.StatusBadRequest, failure, nil)
}

func writeTaskModelValidationError(c *gin.Context, err error) {
	if errors.Is(err, service.ErrBaseModelCheckUnavailable) {
		writeServerError(c)
		return
	}
	if errors.Is(err, service.ErrInvalidBaseModel) {
		tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("unsupported_model"), nil)
		return
	}
	writeServerError(c)
}

func float64Ptr(v float64) *float64 {
	copied := v
	return &copied
}

func extractModelFromBody(body []byte) string {
	var payload struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ""
	}
	return llmadapter.NormalizeModelID(payload.Model)
}
