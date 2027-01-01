package raw_task

import (
	"context"
	"crynux_as/api/llm"
	"crynux_as/api/tools"
	"crynux_as/bridge"
	"crynux_as/config"
	"crynux_as/llmadapter"
	"crynux_as/models"
	"crynux_as/relay"
	"crynux_as/service"
	"crynux_as/service/huggingface"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const weiPerGwei = int64(1_000_000_000)

type llmArgsForPricing struct {
	Model              string                      `json:"model"`
	Dtype              string                      `json:"dtype"`
	QuantizationConfig any                         `json:"quantization_config"`
	GenerationConfig   *models.GPTGenerationConfig `json:"generation_config"`
}

type imageModelArg struct {
	Name string `json:"name"`
}

type imageArgsForPricing struct {
	BaseModel          json.RawMessage `json:"base_model"`
	Dtype              string          `json:"dtype"`
	QuantizationConfig any             `json:"quantization_config"`
}

func CreateTask(c *gin.Context) {
	project := llm.GetProject(c)
	var request CreateTaskRequest
	if !bindJSON(c, &request) {
		return
	}
	prepared, err := prepareTask(c.Request.Context(), project, request)
	if err != nil {
		writePrepareTaskError(c, err)
		return
	}
	job, err := createPreparedTask(c.Request.Context(), project, prepared)
	if err != nil {
		if errors.Is(err, service.ErrInsufficientBalance) {
			writeError(c, http.StatusPaymentRequired, "insufficient_credits")
			return
		}
		writeInternalError(c, err)
		return
	}
	if !rawTaskModelReady(prepared) {
		writeModelNotReadyError(c, gin.H{"client_task_id": job.ID})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": taskViewFromRequest(c, job)})
}

func EstimateTask(c *gin.Context) {
	project := llm.GetProject(c)
	var request CreateTaskRequest
	if !bindJSON(c, &request) {
		return
	}
	view, err := EstimateForProject(c.Request.Context(), project, request)
	if err != nil {
		writePrepareTaskError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": view})
}

func BatchCreate(c *gin.Context) {
	project := llm.GetProject(c)
	var request BatchCreateRequest
	if !bindJSON(c, &request) {
		return
	}
	if len(request.Tasks) == 0 || len(request.Tasks) > maxBatchSize {
		writeError(c, http.StatusBadRequest, "invalid_batch_size")
		return
	}
	results, hasError, err := BatchCreateForProject(c.Request.Context(), project, request.Tasks)
	if err != nil {
		writeInternalError(c, err)
		return
	}
	status := http.StatusOK
	if hasError {
		status = http.StatusBadRequest
	}
	c.JSON(status, gin.H{"message": "success", "data": results})
}

func rawTaskModelReady(prepared *preparedTask) bool {
	if prepared.request.TaskType == nil {
		return false
	}
	switch *prepared.request.TaskType {
	case models.TaskTypeLLM:
		return service.CrynuxLLMModelReady(prepared.model)
	case models.TaskTypeImage:
		return service.CrynuxImageTaskArgsReady(prepared.taskArgs)
	case models.TaskTypeVideo:
		return service.CrynuxVideoTaskArgsReady(prepared.taskArgs)
	default:
		return false
	}
}

func writeModelNotReadyError(c *gin.Context, extra gin.H) {
	tools.WriteAPIError(c, http.StatusBadRequest, service.RequestError("model_not_ready"), extra)
}

func GetTask(c *gin.Context) {
	project := llm.GetProject(c)
	id, err := strconv.ParseUint(c.Param("client_task_id"), 10, 64)
	if err != nil || id == 0 {
		writeError(c, http.StatusBadRequest, "invalid_task_id")
		return
	}
	job, err := loadProjectTask(c.Request.Context(), project.ID, uint(id))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeError(c, http.StatusNotFound, "task_not_found")
			return
		}
		writeInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": taskViewFromRequest(c, job)})
}

func AbortTask(c *gin.Context) {
	project := llm.GetProject(c)
	id, err := strconv.ParseUint(c.Param("client_task_id"), 10, 64)
	if err != nil || id == 0 {
		writeError(c, http.StatusBadRequest, "invalid_task_id")
		return
	}
	job, err := service.AbortRawTaskJob(c.Request.Context(), config.GetDB(), project.ID, uint(id))
	if err != nil {
		writeAbortError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": taskViewFromRequest(c, job)})
}

func BatchAbort(c *gin.Context) {
	project := llm.GetProject(c)
	var request BatchAbortRequest
	if !bindJSON(c, &request) {
		return
	}
	if len(request.ClientTaskIDs) == 0 || len(request.ClientTaskIDs) > maxBatchSize {
		writeError(c, http.StatusBadRequest, "invalid_batch_size")
		return
	}
	items, err := service.AbortRawTaskJobs(c.Request.Context(), config.GetDB(), project.ID, request.ClientTaskIDs)
	if err != nil {
		writeInternalError(c, err)
		return
	}
	results := make([]BatchAbortItem, 0, len(items))
	for _, item := range items {
		if item.Error != "" {
			results = append(results, BatchAbortItem{ClientTaskID: item.ClientTaskID, Error: abortItemError(item.Error)})
			continue
		}
		view := taskViewFromRequest(c, item.Job)
		results = append(results, BatchAbortItem{ClientTaskID: item.ClientTaskID, ClientTask: &view})
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": results})
}

func BatchStatus(c *gin.Context) {
	project := llm.GetProject(c)
	var request BatchStatusRequest
	if !bindJSON(c, &request) {
		return
	}
	if len(request.ClientTaskIDs) == 0 || len(request.ClientTaskIDs) > maxBatchSize {
		writeError(c, http.StatusBadRequest, "invalid_batch_size")
		return
	}
	unique := make([]uint, 0, len(request.ClientTaskIDs))
	seen := map[uint]struct{}{}
	for _, id := range request.ClientTaskIDs {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			unique = append(unique, id)
		}
	}
	var jobs []models.TaskJob
	if err := config.GetDB().WithContext(c.Request.Context()).
		Where("project_id = ? AND id IN ?", project.ID, unique).
		Find(&jobs).Error; err != nil {
		writeInternalError(c, err)
		return
	}
	byID := make(map[uint]*models.TaskJob, len(jobs))
	for i := range jobs {
		byID[jobs[i].ID] = &jobs[i]
	}
	results := make([]BatchStatusItem, 0, len(request.ClientTaskIDs))
	for _, id := range request.ClientTaskIDs {
		job := byID[id]
		if job == nil {
			results = append(results, BatchStatusItem{ClientTaskID: id, Error: service.RequestError("task_not_found")})
			continue
		}
		view := taskViewFromRequest(c, job)
		results = append(results, BatchStatusItem{ClientTaskID: id, ClientTask: &view})
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": results})
}

func DownloadLLM(c *gin.Context) {
	downloadResult(c, models.TaskTypeLLM, 0)
}

func DownloadImage(c *gin.Context) {
	index, err := strconv.ParseUint(c.Param("index"), 10, 64)
	if err != nil {
		writeError(c, http.StatusBadRequest, "invalid_image_index")
		return
	}
	downloadResult(c, models.TaskTypeImage, index)
}

func DownloadVideo(c *gin.Context) {
	downloadResult(c, models.TaskTypeVideo, 0)
}

func downloadResult(c *gin.Context, expectedType models.TaskType, index uint64) {
	project := llm.GetProject(c)
	id, err := strconv.ParseUint(c.Param("client_task_id"), 10, 64)
	if err != nil || id == 0 {
		writeError(c, http.StatusBadRequest, "invalid_task_id")
		return
	}
	job, err := loadProjectTask(c.Request.Context(), project.ID, uint(id))
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			writeInternalError(c, err)
			return
		}
		writeError(c, http.StatusNotFound, "task_not_found")
		return
	}
	if job.TaskType != expectedType {
		writeError(c, http.StatusBadRequest, "result_type_mismatch")
		return
	}
	if job.Status == models.TaskJobStatusFailed {
		writeError(c, http.StatusConflict, "task_failed")
		return
	}
	if job.Status != models.TaskJobStatusCompleted || job.BridgeClientTaskID == nil {
		writeError(c, http.StatusConflict, "task_not_ready")
		return
	}
	if expectedType == models.TaskTypeVideo {
		body, err := service.ReadVideoResultMP4(job.ID)
		if err != nil {
			log.Errorf("Download task result failed: %v", err)
			writeError(c, http.StatusInternalServerError, "result_download_failed")
			return
		}
		c.Header("Content-Disposition", "attachment; filename=0.mp4")
		c.Data(http.StatusOK, "video/mp4", body)
		return
	}
	if expectedType == models.TaskTypeLLM {
		cfg := config.GetConfig()
		client := bridge.NewRawTaskClient(cfg.Bridge.BaseURL, cfg.Bridge.APIKey)
		body, err := client.DownloadLLMResult(c.Request.Context(), *job.BridgeClientTaskID)
		if err != nil {
			log.Errorf("Download task result failed: %v", err)
			writeError(c, http.StatusInternalServerError, "result_download_failed")
			return
		}
		c.Header("Content-Disposition", "attachment; filename=0.json")
		c.Data(http.StatusOK, "application/json", body)
		return
	}
	body, err := service.ReadImageResultPNG(job.ID, index)
	if err != nil {
		log.Errorf("Download task result failed: %v", err)
		writeError(c, http.StatusInternalServerError, "result_download_failed")
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%d.png", index))
	c.Data(http.StatusOK, "image/png", body)
}

// validateRawTaskType accepts Image (0), LLM (1), and Video (3) Raw tasks.
func validateRawTaskType(taskType models.TaskType) error {
	switch taskType {
	case models.TaskTypeImage, models.TaskTypeLLM, models.TaskTypeVideo:
		return nil
	default:
		return errors.New("task_type must be 0, 1, or 3")
	}
}

func defaultRawTaskVersion(taskType models.TaskType, args string) (string, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args), &fields); err != nil || fields == nil {
		return "", errors.New("task_args must be a JSON object")
	}
	if _, ok := fields["version"]; ok {
		return args, nil
	}
	versions := config.GetConfig().TaskVersions
	var version string
	switch taskType {
	case models.TaskTypeImage:
		version = versions.Image
	case models.TaskTypeLLM:
		version = versions.LLM
	case models.TaskTypeVideo:
		version = versions.Video
	default:
		return "", service.RequestError("invalid_task_type")
	}
	encoded, err := json.Marshal(version)
	if err != nil {
		return "", err
	}
	fields["version"] = encoded
	data, err := json.Marshal(fields)
	return string(data), err
}

func validateRawTaskArgsSchema(taskArgs string, taskType models.TaskType) error {
	validationErr, err := models.ValidateTaskArgsJsonStr(taskArgs, taskType)
	if err != nil {
		log.Errorf("Task schema validation unavailable: %v", err)
		return service.RequestError("internal_server_error")
	}
	if validationErr != nil {
		return fmt.Errorf("invalid task_args: %s", validationErr.Error())
	}
	return nil
}

// resolveRawTaskExecution writes a concrete dtype and the remaining execution
// fields into normalized TaskArgs and returns the default min_vram.
func resolveRawTaskExecution(taskType models.TaskType, taskArgs, model, mode string) (service.TaskExecutionResolution, error) {
	switch taskType {
	case models.TaskTypeLLM:
		return service.ResolveRawLLMModelExecution(taskArgs, model)
	case models.TaskTypeImage:
		return service.ResolveImageModelExecution(taskArgs, model)
	case models.TaskTypeVideo:
		return service.ResolveVideoModelExecution(taskArgs, model, mode)
	default:
		return service.TaskExecutionResolution{}, validateRawTaskType(taskType)
	}
}

func rawTaskModelKind(taskType models.TaskType) huggingface.ModelKind {
	switch taskType {
	case models.TaskTypeImage:
		return huggingface.ModelKindSD
	case models.TaskTypeVideo:
		return huggingface.ModelKindVideo
	default:
		return huggingface.ModelKindLLM
	}
}

func prepareTask(ctx context.Context, project *models.Project, request CreateTaskRequest) (*preparedTask, error) {
	if project == nil || request.TaskType == nil {
		return nil, service.RequestError("invalid_task_type")
	}
	taskType := *request.TaskType
	if err := validateRawTaskType(taskType); err != nil {
		return nil, service.RequestError("invalid_task_type")
	}
	if len(request.TaskFee) > 0 {
		return nil, service.ValidationError("invalid_parameter", "task_fee is managed by Crynux AS and must not be provided")
	}
	args, err := defaultRawTaskVersion(taskType, request.TaskArgs)
	if err != nil {
		return nil, err
	}
	request.TaskArgs = args
	if err := validateRawTaskArgsSchema(request.TaskArgs, taskType); err != nil {
		return nil, err
	}
	if err := service.ValidateOptionalQueueTimeout(request.QueueTimeout); err != nil {
		return nil, err
	}
	if strings.TrimSpace(request.RequiredGPU) != "" || request.RequiredGPUVram > 0 {
		return nil, service.ValidationError("invalid_parameter", "required_gpu and required_gpu_vram are not supported")
	}

	taskArgs, err := service.NormalizeTaskArgsModelNames(request.TaskArgs, taskType)
	if err != nil {
		return nil, err
	}
	model, _, _, _, err := parseTaskArgs(taskType, taskArgs)
	if err != nil {
		return nil, err
	}
	var mode string
	if taskType == models.TaskTypeVideo {
		mode, err = videoInputMode(taskArgs)
		if err != nil {
			return nil, fmt.Errorf("invalid task_args: %w", err)
		}
	}
	resolved, err := resolveRawTaskExecution(taskType, taskArgs, model, mode)
	if err != nil {
		return nil, err
	}
	taskArgs = resolved.TaskArgsJSON
	if err := validateRawTaskArgsSchema(taskArgs, taskType); err != nil {
		return nil, err
	}
	model, dtype, quantConfig, maxTokens, err := parseTaskArgs(taskType, taskArgs)
	if err != nil {
		return nil, err
	}
	if err := models.ValidateTaskArgsQuantizationCompat(taskArgs, taskType); err != nil {
		return nil, fmt.Errorf("invalid task_args: %s", err.Error())
	}
	if err := models.ValidateTaskArgsFieldRules(
		taskArgs,
		taskType,
		config.GetConfig().TaskArgsRules.FieldForbiddenModels,
	); err != nil {
		return nil, fmt.Errorf("invalid task_args: %s", err.Error())
	}
	if err := models.ValidateCrynuxTaskArgsSize(taskArgs, config.GetConfig().LLM.MaxCrynuxTaskArgsBytes); err != nil {
		return nil, err
	}
	if err := service.ValidateTaskModel(ctx, rawTaskModelKind(taskType), model); err != nil {
		return nil, err
	}
	if taskType == models.TaskTypeVideo {
		if err := validateVideoMode(model, mode, resolved.VideoModes); err != nil {
			return nil, fmt.Errorf("invalid task_args: %w", err)
		}
	}
	minVram := request.MinVram
	if minVram != nil && *minVram == 0 {
		return nil, service.ValidationError("invalid_parameter", "Set min_vram to a positive integer.")
	}
	if minVram == nil {
		defaultMinVram := resolved.MinVRAM
		minVram = &defaultMinVram
	}
	billedVram := *minVram
	priority, err := service.ResolveEffectivePriorityGwei(project)
	if err != nil {
		if service.FeeError(err) != nil {
			return nil, err
		}
		log.Errorf("Raw task pricing failed: %v", err)
		return nil, service.RequestError("internal_server_error")
	}
	query := relay.ExecutionTimeQuery{
		Model:              model,
		Dtype:              dtype,
		QuantizationConfig: quantConfig,
		MinVRAM:            minVram,
	}
	var estimate *service.CalcTaskFeeResult
	var llmBilling *models.LLMTaskBillingData
	var promptTokensEstimate *uint64
	var completionTokensEstimate *uint64
	switch taskType {
	case models.TaskTypeImage:
		estimate, err = service.EstimateImageTaskFee(ctx, service.CalcImageTaskFeeInput{
			Project: project, TaskArgs: taskArgs, Query: query, PriorityGwei: priority,
			EffectiveVram: billedVram,
		})
	case models.TaskTypeVideo:
		estimate, err = service.EstimateVideoTaskFee(ctx, service.CalcImageTaskFeeInput{
			Project: project, TaskArgs: taskArgs, Query: query, PriorityGwei: priority,
			EffectiveVram: billedVram,
		})
	default:
		promptTokens := uint64((utf8.RuneCountInString(taskArgs) + 3) / 4)
		completionTokens := maxTokens
		promptTokensEstimate = &promptTokens
		completionTokensEstimate = &completionTokens
		estimate, err = service.EstimateLLMTaskFeeWithQuery(ctx, project, query, billedVram, priority, promptTokens, maxTokens)
		if err == nil {
			llmBilling = &models.LLMTaskBillingData{
				VramWeight: estimate.VramWeight, ConstantSeconds: estimate.ConstantSeconds,
				SecondsPerInputToken:  estimate.SecondsPerInputToken,
				SecondsPerOutputToken: estimate.SecondsPerOutputToken,
				CreditsPerGwei:        config.GetConfig().LLM.CreditsPerGwei,
			}
		}
	}
	if err != nil {
		if service.FeeError(err) != nil {
			return nil, err
		}
		log.Errorf("Raw task pricing failed: %v", err)
		return nil, service.RequestError("internal_server_error")
	}
	priority = estimate.PriorityGwei
	taskFeeWei := new(big.Int).Mul(estimate.TaskFeeGwei, big.NewInt(weiPerGwei))
	return &preparedTask{
		request:                  request,
		model:                    model,
		taskArgs:                 taskArgs,
		minVram:                  minVram,
		billedVram:               billedVram,
		priority:                 priority.String(),
		taskFeeGwei:              estimate.TaskFeeGwei.String(),
		taskFeeWei:               taskFeeWei.String(),
		credits:                  estimate.Credits.String(),
		estimatedNodeSeconds:     estimate.EstimatedNodeSeconds,
		vramWeight:               estimate.VramWeight,
		promptTokensEstimate:     promptTokensEstimate,
		completionTokensEstimate: completionTokensEstimate,
		llmBilling:               llmBilling,
	}, nil
}

func parseTaskArgs(taskType models.TaskType, raw string) (model, dtype string, quantConfig any, maxTokens uint64, err error) {
	if taskType == models.TaskTypeLLM {
		var args llmArgsForPricing
		if err = json.Unmarshal([]byte(raw), &args); err != nil {
			return
		}
		model = llmadapter.NormalizeModelID(args.Model)
		dtype = strings.ToLower(strings.TrimSpace(args.Dtype))
		quantConfig = args.QuantizationConfig
		if args.GenerationConfig != nil && args.GenerationConfig.MaxNewTokens > 0 {
			maxTokens = uint64(args.GenerationConfig.MaxNewTokens)
		} else {
			maxTokens = config.GetConfig().LLM.DefaultMaxTokens
		}
	} else {
		var args imageArgsForPricing
		if err = json.Unmarshal([]byte(raw), &args); err != nil {
			return
		}
		dtype = strings.ToLower(strings.TrimSpace(args.Dtype))
		quantConfig = args.QuantizationConfig
		var name string
		if json.Unmarshal(args.BaseModel, &name) == nil {
			model = llmadapter.NormalizeModelID(name)
		} else {
			var base imageModelArg
			if err = json.Unmarshal(args.BaseModel, &base); err != nil {
				return
			}
			model = llmadapter.NormalizeModelID(base.Name)
		}
	}
	if model == "" {
		err = errors.New("task_args model is required")
	}
	return
}

func createPreparedTask(ctx context.Context, project *models.Project, prepared *preparedTask) (*models.TaskJob, error) {
	priority, _ := new(big.Int).SetString(prepared.priority, 10)
	fee, _ := new(big.Int).SetString(prepared.taskFeeWei, 10)
	credits, _ := new(big.Int).SetString(prepared.credits, 10)
	return service.ReserveCreditsAndCreateRawTaskJob(ctx, config.GetDB(), service.CreateRawTaskJobInput{
		Project: project, TaskType: *prepared.request.TaskType, Model: prepared.model,
		TaskArgsJSON: prepared.taskArgs,
		MinVram:      prepared.minVram,
		PriorityGwei: priority, BilledVram: prepared.billedVram, TaskFeeWei: fee,
		LLMBilling: prepared.llmBilling, SettlementCredits: credits, CreditsToLock: credits,
		QueueTimeout: prepared.request.QueueTimeout,
	})
}

func loadProjectTask(ctx context.Context, projectID, id uint) (*models.TaskJob, error) {
	var job models.TaskJob
	err := config.GetDB().WithContext(ctx).Where("project_id = ? AND id = ?", projectID, id).First(&job).Error
	return &job, err
}

func taskViewFromRequest(_ *gin.Context, job *models.TaskJob) TaskView {
	return taskView(job, tools.PublicOrigin())
}

func taskView(job *models.TaskJob, origin string) TaskView {
	status := "running"
	phase := job.Phase
	if job.Status == models.TaskJobStatusCompleted {
		status = "success"
		phase = "success"
	} else if job.Status == models.TaskJobStatusFailed {
		status = "failed"
		phase = "failed"
	} else if phase == "" || job.Status == models.TaskJobStatusPendingSubmit {
		phase = "queued"
	}
	view := TaskView{
		ID:                    job.ID,
		TaskType:              job.TaskType,
		Status:                status,
		Phase:                 phase,
		EstimatedCompletionAt: job.EstimatedCompletionAt,
		CreatedAt:             job.CreatedAt,
		UpdatedAt:             job.UpdatedAt,
	}
	if status == "failed" {
		view.ErrorCode, view.ErrorMessage = service.TaskFailure(job.AbortReason, job.ErrorMessage)
	}
	if status != "running" || phase != "running" {
		view.EstimatedCompletionAt = nil
	}
	if job.ResultDownloadHash != nil && *job.ResultDownloadHash != "" {
		view.ResultDownloadHash = *job.ResultDownloadHash
	}
	if status == "success" && view.ResultDownloadHash != "" && origin != "" {
		switch job.TaskType {
		case models.TaskTypeImage:
			count := uint64(1)
			if n, err := service.ImageCountFromTaskArgs(job.TaskArgsJSON); err == nil && n > 0 {
				count = n
			}
			urls := make([]string, 0, count)
			for i := uint64(0); i < count; i++ {
				urls = append(urls, fmt.Sprintf("%s/api/result/%s/images/%d", origin, view.ResultDownloadHash, i))
			}
			view.ResultDownloadURLs = urls
		case models.TaskTypeVideo:
			view.ResultDownloadURL = fmt.Sprintf("%s/api/result/%s/video", origin, view.ResultDownloadHash)
		}
	}
	return view
}

func writeError(c *gin.Context, status int, code string) {
	tools.WriteAPIError(c, status, service.RequestError(code), nil)
}

func bindJSON(c *gin.Context, dest any) bool {
	if err := c.ShouldBindJSON(dest); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(c, http.StatusRequestEntityTooLarge, "request_too_large")
			return false
		}
		writeError(c, http.StatusBadRequest, "invalid_request_body")
		return false
	}
	return true
}

func writeAbortError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrRawTaskAbortNotFound):
		writeError(c, http.StatusNotFound, "task_not_found")
	case errors.Is(err, service.ErrRawTaskAbortAlreadyComplete), errors.Is(err, service.ErrRawTaskAbortNotCancellable):
		writeError(c, http.StatusConflict, "not_cancellable")
	case errors.Is(err, service.ErrRawTaskAbortTemporary):
		writeError(c, http.StatusServiceUnavailable, "temporary_error")
	default:
		writeInternalError(c, err)
	}
}

func writePrepareTaskError(c *gin.Context, err error) {
	failure := PrepareError(err)
	if failure.Type == "server_error" {
		writeInternalError(c, err)
		return
	}
	tools.WriteAPIError(c, http.StatusBadRequest, failure, nil)
}

func writeInternalError(c *gin.Context, err error) {
	log.Errorf("Raw task API failed: %v", err)
	writeError(c, http.StatusInternalServerError, "internal_server_error")
}

func abortItemError(reason string) *service.APIError {
	switch reason {
	case "task not found":
		return service.RequestError("task_not_found")
	case "not_cancellable":
		return service.RequestError("not_cancellable")
	default:
		return service.RequestError("temporary_error")
	}
}

// PrepareError maps task preparation errors for HTTP and MCP callers.
func PrepareError(err error) *service.APIError {
	if e := service.FeeError(err); e != nil {
		return e
	}
	var failure *service.APIError
	if errors.As(err, &failure) {
		return failure
	}
	if errors.Is(err, service.ErrInvalidBaseModel) {
		return service.RequestError("unsupported_model")
	}
	if errors.Is(err, service.ErrQueueTimeoutZero) {
		return service.RequestError("invalid_queue_timeout")
	}
	if errors.Is(err, service.ErrBaseModelCheckUnavailable) {
		return service.RequestError("internal_server_error")
	}
	return service.ValidationError("task_args_invalid", strings.TrimPrefix(err.Error(), "invalid task_args: "))
}
