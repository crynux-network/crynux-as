package responses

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
	"strings"

	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
)

const projectContextKey = "llm_project"

func CreateResponse(c *gin.Context) {
	project := getProject(c)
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
	req, err := llmadapter.ParseResponsesRequest(body)
	if err != nil {
		writeLLMAdapterError(c, err)
		return
	}

	db := config.GetDB()
	var history []models.Message
	if strings.TrimSpace(req.PreviousResponseID) != "" {
		prevJob, err := service.LoadPreviousResponsesJob(
			c.Request.Context(),
			db,
			project.ID,
			req.PreviousResponseID,
			appCfg.LLM.JobRetentionDays,
		)
		if err != nil {
			if errors.Is(err, service.ErrPreviousResponsesInvalid) {
				writeLLMAdapterError(c, llmadapter.NewValidationError("previous_response_id", "previous response is invalid"))
				return
			}
			writeLLMAdapterError(c, err)
			return
		}
		if prevJob.RawResultJSON == nil {
			tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("invalid_previous_response_id"), nil)
			return
		}
		history, err = llmadapter.BuildResponsesHistoryFromPreviousJob(prevJob.PublicID, prevJob.TaskArgsJSON, *prevJob.RawResultJSON)
		if err != nil {
			writeLLMAdapterError(c, err)
			return
		}
	}

	taskArgsJSON, err := llmadapter.BuildResponsesTaskArgsWithHistory(req, history, int(appCfg.LLM.DefaultMaxTokens))
	if err != nil {
		writeLLMAdapterError(c, err)
		return
	}
	dtype := req.Dtype
	if req.HasDtype {
		concrete, parseErr := models.ParseConcreteDType(req.Dtype)
		if parseErr != nil {
			tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("invalid_parameter", parseErr.Error()), nil)
			return
		}
		dtype = string(concrete)
	}
	execution := service.ResolveLLMModelExecution(req.Model, dtype, req.QuantizationConfig)
	taskArgsJSON, err = service.ApplyLLMExecutionToTaskArgsJSON(taskArgsJSON, execution)
	if err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("internal_server_error"), nil)
		return
	}
	if err := models.ValidateTaskArgsQuantizationCompat(taskArgsJSON, models.TaskTypeLLM); err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.ValidationError("task_args_invalid", err.Error()), nil)
		return
	}
	if err := models.ValidateCrynuxTaskArgsSize(taskArgsJSON, appCfg.LLM.MaxCrynuxTaskArgsBytes); err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("request_too_large"), nil)
		return
	}

	userVram, err := vramlimit.ResolveUserVramLimit(req.VramLimit, c.Param("vram_limit"))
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
		req.Model,
	); err != nil {
		if errors.Is(err, service.ErrBaseModelCheckUnavailable) {
			writeServerError(c)
			return
		}
		if errors.Is(err, service.ErrInvalidBaseModel) {
			tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("unsupported_model"), nil)
			return
		}
		writeServerError(c)
		return
	}

	estPrompt := service.EstimatePromptTokensFromResponsesBody(body)
	maxCompletion := service.ResolveMaxCompletionTokens(nil, req.MaxOutputTokens, appCfg.LLM.DefaultMaxTokens)
	priorityGwei, err := service.ResolveEffectivePriorityGwei(project)
	if err != nil {
		log.Errorf("Resolve effective priority failed for project %d: %v", project.ID, err)
		writeServerError(c)
		return
	}
	query := relay.ExecutionTimeQuery{
		Model:              req.Model,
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
		log.Errorf("Task fee estimation failed for project %d model %s: %v", project.ID, req.Model, err)
		writeServerError(c)
		return
	}
	priorityGwei = taskFee.PriorityGwei

	if err := service.ValidateOptionalQueueTimeout(req.QueueTimeout); err != nil {
		tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("invalid_queue_timeout"), nil)
		return
	}

	jobInput := service.CreateTaskJobInput{
		Project:               project,
		APIType:               models.TaskAPITypeResponses,
		Model:                 req.Model,
		BilledVram:            effectiveVram,
		Background:            req.Background,
		RequestBody:           body,
		TaskArgsJSON:          taskArgsJSON,
		PriorityGwei:          priorityGwei,
		TaskFeeGwei:           taskFee.TaskFeeGwei,
		MedianPriorityGwei:    taskFee.MedianPriorityGwei,
		EstimatedNodeSeconds:  float64Ptr(taskFee.EstimatedNodeSeconds),
		VramWeight:            float64Ptr(taskFee.VramWeight),
		ConstantSeconds:       float64Ptr(taskFee.ConstantSeconds),
		SecondsPerInputToken:  float64Ptr(taskFee.SecondsPerInputToken),
		SecondsPerOutputToken: float64Ptr(taskFee.SecondsPerOutputToken),
		CreditsToLock:         taskFee.Credits,
		QueueTimeout:          req.QueueTimeout,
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

	if !service.CrynuxLLMModelReady(req.Model) {
		extra := gin.H{}
		if job.PublicID != "" {
			extra["id"] = job.PublicID
		}
		writeModelNotReadyError(c, extra)
		return
	}

	if req.Background {
		writeResponsesJob(c, job, llmadapter.ResponsesStatusQueued)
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
		payload, err := loadResponsesPayload(finalJob)
		if err != nil {
			log.Errorf("format failed response job %d: %v", finalJob.ID, err)
			writeServerError(c)
			return
		}
		c.Data(http.StatusOK, "application/json", payload)
		return
	}

	if finalJob.FormattedResultJSON == nil {
		writeServerError(c)
		return
	}
	c.Data(http.StatusOK, "application/json", []byte(*finalJob.FormattedResultJSON))
}

func GetResponse(c *gin.Context) {
	project := getProject(c)
	if project == nil {
		writeAuthError(c, "invalid_credentials")
		return
	}

	publicID := strings.TrimSpace(c.Param("response_id"))
	if publicID == "" {
		tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("invalid_response_id"), nil)
		return
	}

	db := config.GetDB()
	job, err := service.GetTaskJobByPublicID(c.Request.Context(), db, project.ID, publicID)
	if err != nil {
		if errors.Is(err, service.ErrTaskJobNotFound) {
			tools.WriteAPIError(c, http.StatusNotFound, service.RequestError("response_not_found"), nil)
			return
		}
		log.Errorf("load response job for project %d public_id %s: %v", project.ID, publicID, err)
		writeServerError(c)
		return
	}
	if job.APIType != models.TaskAPITypeResponses {
		tools.WriteAPIError(c, http.StatusNotFound, service.RequestError("response_not_found"), nil)
		return
	}
	if service.IsResponsesJobExpired(job, config.GetConfig().LLM.JobRetentionDays) {
		tools.WriteAPIError(c, http.StatusNotFound, service.RequestError("response_not_found"), nil)
		return
	}

	payload, err := loadResponsesPayload(job)
	if err != nil {
		log.Errorf("format response job %d failed: %v", job.ID, err)
		writeServerError(c)
		return
	}

	c.Data(http.StatusOK, "application/json", payload)
}

func getProject(c *gin.Context) *models.Project {
	v, ok := c.Get(projectContextKey)
	if !ok {
		return nil
	}
	project, _ := v.(*models.Project)
	return project
}

func writeAuthError(c *gin.Context, code string) {
	tools.WriteAPIError(c, http.StatusUnauthorized, service.RequestError(code), nil)
}

func writeModelNotReadyError(c *gin.Context, extra gin.H) {
	tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("model_not_ready"), extra)
}

func writeRequestBodyReadError(c *gin.Context, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		tools.WriteAPIError(c, http.StatusRequestEntityTooLarge, service.RequestError("request_too_large"), nil)
		return
	}
	tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("invalid_request_body"), nil)
}

func writeServerError(c *gin.Context) {
	tools.WriteAPIError(c, http.StatusInternalServerError, service.RequestError("internal_server_error"), nil)
}

func writeLLMAdapterError(c *gin.Context, err error) {
	failure := service.AdapterError(err)
	if failure.Type == "server_error" {
		log.Errorf("Request adaptation failed: %v", err)
	}
	tools.WriteAPIError(c, http.StatusBadRequest, failure, nil)
}

func writeResponsesJob(c *gin.Context, job *models.TaskJob, status string) {
	payload, err := llmadapter.FormatResponsesPendingObject(llmadapter.ResponsesObjectParams{
		ID:         job.PublicID,
		Model:      job.Model,
		CreatedAt:  job.CreatedAt.Unix(),
		Status:     status,
		Background: job.Background,
	})
	if err != nil {
		log.Errorf("format pending response for job %d failed: %v", job.ID, err)
		writeServerError(c)
		return
	}
	c.Data(http.StatusOK, "application/json", payload)
}

func loadResponsesPayload(job *models.TaskJob) ([]byte, error) {
	if job.Status == models.TaskJobStatusCompleted && job.FormattedResultJSON != nil {
		return []byte(*job.FormattedResultJSON), nil
	}
	params := responsesObjectParamsFromJob(job)
	if job.Status == models.TaskJobStatusFailed {
		return llmadapter.FormatResponsesObject(params, nil)
	}
	return llmadapter.FormatResponsesPendingObject(params)
}

func responsesObjectParamsFromJob(job *models.TaskJob) llmadapter.ResponsesObjectParams {
	status := llmadapter.ResponsesStatusQueued
	switch job.Status {
	case models.TaskJobStatusSubmitted, models.TaskJobStatusInProgress:
		status = llmadapter.ResponsesStatusInProgress
	case models.TaskJobStatusCompleted:
		status = llmadapter.ResponsesStatusCompleted
	case models.TaskJobStatusFailed:
		status = llmadapter.ResponsesStatusFailed
	}

	params := llmadapter.ResponsesObjectParams{
		ID:         job.PublicID,
		Model:      job.Model,
		CreatedAt:  job.CreatedAt.Unix(),
		Status:     status,
		Background: job.Background,
	}
	if job.Status == models.TaskJobStatusFailed {
		params.Error = service.JobAPIError(job.AbortReason, job.ErrorMessage)
	}
	return params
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
