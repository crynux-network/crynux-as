package mcp

import (
	"context"
	"crynux_as/api/llm"
	"crynux_as/api/raw_task"
	"crynux_as/config"
	"crynux_as/models"
	"crynux_as/service"
	"encoding/json"
	"errors"
	"fmt"
	log "github.com/sirupsen/logrus"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

type contextKey string

const projectContextKey contextKey = "mcp_project"

func InitRoutes(engine *gin.Engine) {
	mcpServer := newProjectMCPServer()
	httpServer := mcpserver.NewStreamableHTTPServer(mcpServer)
	group := engine.Group("/api/:endpoint_token/mcp")
	group.Use(llm.ProjectAuthMiddleware())
	pathKeyGroup := engine.Group("/api/:endpoint_token/:api_key/mcp")
	pathKeyGroup.Use(llm.ProjectAPIKeyPathAuthMiddleware())
	setProjectContext := func(c *gin.Context) {
		projectFromGin(c)
		c.Next()
	}
	group.Use(setProjectContext)
	pathKeyGroup.Use(setProjectContext)
	handler := gin.WrapH(httpServer)
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		group.Handle(method, "", handler)
		group.Handle(method, "/*path", handler)
		pathKeyGroup.Handle(method, "", handler)
	}
}

func projectFromGin(c *gin.Context) context.Context {
	ctx := c.Request.Context()
	if project := llm.GetProject(c); project != nil {
		ctx = context.WithValue(ctx, projectContextKey, project)
	}
	c.Request = c.Request.WithContext(ctx)
	return ctx
}

func getProject(ctx context.Context) (*models.Project, error) {
	project, _ := ctx.Value(projectContextKey).(*models.Project)
	if project == nil {
		return nil, errors.New("project is not authenticated")
	}
	return project, nil
}

const createTaskGuideHint = "Before calling, read resource crynux://guides/raw-task for usage (model selection, model_not_ready, results, Cost Level, and what vram-models vs task-args guides contain). For which model/quant to run on a GPU class read crynux://guides/vram-models. For TaskArgs fields and full example JSON read crynux://guides/task-args/llm, crynux://guides/task-args/image, or crynux://guides/task-args/video. For Cost Level changes read crynux://guides/cost-level and use get_cost_level / set_cost_level / get_cost_level_hints. "

const costLevelGuideHint = "Before calling, read resource crynux://guides/cost-level. "

func newProjectMCPServer() *mcpserver.MCPServer {
	s := mcpserver.NewMCPServer(
		"crynux-as",
		"1.0.0",
		mcpserver.WithToolCapabilities(true),
		mcpserver.WithResourceCapabilities(true, true),
		mcpserver.WithPromptCapabilities(true),
		mcpserver.WithRecovery(),
	)

	s.AddTool(mcp.NewTool(
		"list_models",
		mcp.WithDescription("List Crynux AS models. catalog may be all, chat, image, or video. Prefer rows with on_disk_node_count >= 1. Copy execution fields from one row. For video, check generation_modes (empty means unspecified) and copy loras, not generation_modes, into TaskArgs."),
		mcp.WithString("catalog", mcp.Description("Optional catalog filter: all, chat, image, or video. Default all.")),
	), handleListModels)

	s.AddTool(mcp.NewTool(
		"create_task",
		mcp.WithDescription(createTaskGuideHint+"Create one Raw Task. task_type is 0 Image, 1 LLM, or 3 Video. model_not_ready responses still include client_task_id and the task keeps running—continue with get_task. On success, Image tasks include result_download_urls and Video tasks include result_download_url. Remote MCP has no image/video save tools; install the local MCP package for bulk local save."),
		mcp.WithString("task_args", mcp.Required(), mcp.Description("TaskArgs JSON string for the selected task_type.")),
		mcp.WithNumber("task_type", mcp.Required(), mcp.Description("0 Image, 1 LLM, or 3 Video.")),
		mcp.WithNumber("min_vram", mcp.Description("Optional minimum VRAM in GB.")),
		mcp.WithNumber("queue_timeout", mcp.Description("Optional positive integer seconds to wait for a node. Pair with project Cost Level based on budget and urgency. Omit for the Relay default.")),
	), handleCreateTask)

	s.AddTool(mcp.NewTool(
		"batch_create_tasks",
		mcp.WithDescription(createTaskGuideHint+"Create 1 to 100 Raw Tasks in one call. Same task fields as create_task per item. Items may return model_not_ready with client_task_id while the task keeps running."),
		mcp.WithString("tasks_json", mcp.Required(), mcp.Description("JSON array of create task objects with task_args, task_type, and optional min_vram and queue_timeout. Pair each queue_timeout (positive integer seconds) with the project Cost Level based on budget and urgency.")),
	), handleBatchCreateTasks)

	s.AddTool(mcp.NewTool(
		"estimate_task_credits",
		mcp.WithDescription(costLevelGuideHint+"Dry-run create-time Credits and fee for one Raw Task under the current Cost Level. Same task_args, task_type, and optional min_vram as create_task. Does not create a job or lock Credits. This is a create-time estimate; LLM settlement MAY differ when actual token usage differs from precheck estimates. Image and Video settlement matches the create-time Credits."),
		mcp.WithString("task_args", mcp.Required(), mcp.Description("TaskArgs JSON string for the selected task_type.")),
		mcp.WithNumber("task_type", mcp.Required(), mcp.Description("0 Image, 1 LLM, or 3 Video.")),
		mcp.WithNumber("min_vram", mcp.Description("Optional minimum VRAM in GB.")),
	), handleEstimateTaskCredits)

	s.AddTool(mcp.NewTool(
		"get_task",
		mcp.WithDescription("Get one Raw Task status view by client_task_id. Use after create, including after model_not_ready. On Image/Video success the view includes result_download_urls or result_download_url."),
		mcp.WithNumber("client_task_id", mcp.Required(), mcp.Description("Local task_jobs.id.")),
	), handleGetTask)

	s.AddTool(mcp.NewTool(
		"batch_get_task_status",
		mcp.WithDescription("Get status for 1 to 100 Raw Tasks."),
		mcp.WithString("client_task_ids_json", mcp.Required(), mcp.Description("JSON array of client_task_id numbers.")),
	), handleBatchGetTaskStatus)

	s.AddTool(mcp.NewTool(
		"abort_task",
		mcp.WithDescription("Abort one Raw Task by client_task_id."),
		mcp.WithNumber("client_task_id", mcp.Required(), mcp.Description("Local task_jobs.id.")),
	), handleAbortTask)

	s.AddTool(mcp.NewTool(
		"batch_abort_tasks",
		mcp.WithDescription("Abort 1 to 100 Raw Tasks."),
		mcp.WithString("client_task_ids_json", mcp.Required(), mcp.Description("JSON array of client_task_id numbers.")),
	), handleBatchAbortTasks)

	s.AddTool(mcp.NewTool(
		"get_task_llm",
		mcp.WithDescription("Fetch the LLM result JSON text for a successful LLM Raw Task and return it in the tool result. Prefer this for short chat outputs; use the local MCP save_task_llm tool for large dumps."),
		mcp.WithNumber("client_task_id", mcp.Required(), mcp.Description("Local task_jobs.id of an LLM task.")),
	), handleGetTaskLLM)

	s.AddTool(mcp.NewTool(
		"get_cost_level",
		mcp.WithDescription(costLevelGuideHint+"Return the project's Cost Level settings: cost_level_mode, priority_gwei, auto_queue_position, auto_max_credits_per_task."),
	), handleGetCostLevel)

	s.AddTool(mcp.NewTool(
		"set_cost_level",
		mcp.WithDescription(costLevelGuideHint+"Partially update project Cost Level. Provide at least one of cost_level_mode, priority_gwei, auto_queue_position, auto_max_credits_per_task. priority_gwei is Gwei and must be a positive multiple of 1000. Do not call this tool unless the user explicitly authorizes changing Cost Level; without that authorization, only propose suggested settings."),
		mcp.WithString("cost_level_mode", mcp.Description("static or auto.")),
		mcp.WithString("priority_gwei", mcp.Description("Static Cost Level as decimal integer Gwei string (multiple of 1000).")),
		mcp.WithNumber("auto_queue_position", mcp.Description("Auto queue position from 0 to 100.")),
		mcp.WithString("auto_max_credits_per_task", mcp.Description("Max Credits per task as a positive decimal integer string.")),
	), handleSetCostLevel)

	s.AddTool(mcp.NewTool(
		"get_cost_level_hints",
		mcp.WithDescription(costLevelGuideHint+"Return Crynux Network Static min/max priority, median, live queue high/low, default Max Credits, credits_per_gwei, and base_vram for judging Cost Level settings."),
	), handleGetCostLevelHints)

	s.AddResource(mcp.NewResource(
		guideURIRawTask,
		"Raw Task and MCP guide",
		mcp.WithResourceDescription("Crynux AS MCP overview: workflow, model selection, what vram-models vs task-args guides contain, Cost Level pointer, and errors including model_not_ready."),
		mcp.WithMIMEType("text/markdown"),
	), handleGuideResource)

	s.AddResource(mcp.NewResource(
		guideURICostLevel,
		"Cost Level guide",
		mcp.WithResourceDescription("Cost Level modes, field values, hints for reasonableness, create-time Credits estimate, and MCP get/set tools."),
		mcp.WithMIMEType("text/markdown"),
	), handleGuideResource)

	s.AddResource(mcp.NewResource(
		guideURIVramModels,
		"VRAM and model guide",
		mcp.WithResourceDescription("Model/quant selection only: primary LLM/Image/Video picks and video T2V/I2V/FLF2V checkpoints by 24/32/80/96 GB. No TaskArgs JSON — use the task-args guides for fields and examples."),
		mcp.WithMIMEType("text/markdown"),
	), handleGuideResource)

	s.AddResource(mcp.NewResource(
		guideURITaskArgsLLM,
		"LLM TaskArgs guide",
		mcp.WithResourceDescription("LLM TaskArgs field reference and complete example JSON for each VRAM-tier LLM pick. Model/quant tables are in crynux://guides/vram-models."),
		mcp.WithMIMEType("text/markdown"),
	), handleGuideResource)

	s.AddResource(mcp.NewResource(
		guideURITaskArgsImage,
		"Image TaskArgs guide",
		mcp.WithResourceDescription("Image TaskArgs field reference and complete example JSON for each VRAM-tier Image pick. Model/quant tables are in crynux://guides/vram-models."),
		mcp.WithMIMEType("text/markdown"),
	), handleGuideResource)

	s.AddResource(mcp.NewResource(
		guideURITaskArgsVideo,
		"Video TaskArgs guide",
		mcp.WithResourceDescription("Video TaskArgs field reference and complete example JSON for T2V/I2V/FLF2V per VRAM tier. Checkpoint pick tables are in crynux://guides/vram-models."),
		mcp.WithMIMEType("text/markdown"),
	), handleGuideResource)

	s.AddPrompt(mcp.NewPrompt(
		"run_llm_task",
		mcp.WithPromptDescription("Run one LLM Raw Task end-to-end and return the text result."),
		mcp.WithArgument("user_request",
			mcp.ArgumentDescription("What the user wants the LLM task to do."),
			mcp.RequiredArgument(),
		),
	), handleRunTaskPrompt)

	s.AddPrompt(mcp.NewPrompt(
		"run_image_task",
		mcp.WithPromptDescription("Run one Image Raw Task end-to-end and present public download URLs."),
		mcp.WithArgument("user_request",
			mcp.ArgumentDescription("What image the user wants to generate or edit."),
			mcp.RequiredArgument(),
		),
	), handleRunTaskPrompt)

	s.AddPrompt(mcp.NewPrompt(
		"run_video_task",
		mcp.WithPromptDescription("Run one Video Raw Task end-to-end and present the public download URL."),
		mcp.WithArgument("user_request",
			mcp.ArgumentDescription("What video the user wants to generate."),
			mcp.RequiredArgument(),
		),
	), handleRunTaskPrompt)

	return s
}

func handleListModels(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if _, err := getProject(ctx); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	catalog := strings.ToLower(strings.TrimSpace(req.GetString("catalog", "all")))
	var data []any
	switch catalog {
	case "", "all":
		data = service.ListModelsCatalogAll()
	case "chat":
		data = service.ListModelsCatalogChat()
	case "image":
		data = service.ListModelsCatalogImage()
	case "video":
		data = service.ListModelsCatalogVideo()
	default:
		return mcp.NewToolResultError("catalog must be all, chat, image, or video"), nil
	}
	return jsonToolResult(gin.H{"object": "list", "data": data})
}

func handleCreateTask(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	project, err := getProject(ctx)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	createReq, err := parseCreateRequest(req)
	if err != nil {
		return taskToolError(err), nil
	}
	outcome, err := raw_task.CreateForProject(ctx, project, createReq)
	if err != nil {
		return taskToolError(err), nil
	}
	if outcome.Failure != nil && outcome.View == nil {
		return structuredToolError(outcome.Failure), nil
	}
	payload := gin.H{}
	if outcome.View != nil {
		payload["client_task"] = *outcome.View
	}
	if outcome.ModelNotReady {
		payload["error"] = outcome.Failure
		payload["client_task_id"] = outcome.ClientTaskID
		return jsonToolResult(payload)
	}
	return jsonToolResult(payload)
}

func handleBatchCreateTasks(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	project, err := getProject(ctx)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	raw := strings.TrimSpace(req.GetString("tasks_json", ""))
	var tasks []raw_task.CreateTaskRequest
	if err := json.Unmarshal([]byte(raw), &tasks); err != nil {
		return mcp.NewToolResultError("tasks_json must be a JSON array of create task objects"), nil
	}
	results, hasError, err := raw_task.BatchCreateForProject(ctx, project, tasks)
	if err != nil {
		return taskToolError(err), nil
	}
	return jsonToolResult(gin.H{"has_error": hasError, "data": results})
}

func handleGetTask(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	project, err := getProject(ctx)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	id, err := req.RequireInt("client_task_id")
	if err != nil || id <= 0 {
		return structuredToolError(service.RequestError("invalid_task_id")), nil
	}
	view, err := raw_task.GetForProject(ctx, project.ID, uint(id))
	if err != nil {
		return taskToolError(err), nil
	}
	return jsonToolResult(view)
}

func handleBatchGetTaskStatus(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	project, err := getProject(ctx)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ids, err := parseIDList(req.GetString("client_task_ids_json", ""))
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	items, err := raw_task.BatchStatusForProject(ctx, project.ID, ids)
	if err != nil {
		return taskToolError(err), nil
	}
	return jsonToolResult(gin.H{"data": items})
}

func handleAbortTask(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	project, err := getProject(ctx)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	id, err := req.RequireInt("client_task_id")
	if err != nil || id <= 0 {
		return structuredToolError(service.RequestError("invalid_task_id")), nil
	}
	view, err := raw_task.AbortForProject(ctx, project.ID, uint(id))
	if err != nil {
		return taskToolError(err), nil
	}
	return jsonToolResult(view)
}

func handleBatchAbortTasks(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	project, err := getProject(ctx)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ids, err := parseIDList(req.GetString("client_task_ids_json", ""))
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	items, err := raw_task.BatchAbortForProject(ctx, project.ID, ids)
	if err != nil {
		return taskToolError(err), nil
	}
	return jsonToolResult(gin.H{"data": items})
}

func handleGetTaskLLM(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	project, err := getProject(ctx)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	id, err := req.RequireInt("client_task_id")
	if err != nil || id <= 0 {
		return structuredToolError(service.RequestError("invalid_task_id")), nil
	}
	body, err := raw_task.GetLLMResultForProject(ctx, project.ID, uint(id))
	if err != nil {
		return taskToolError(err), nil
	}
	return mcp.NewToolResultText(string(body)), nil
}

func handleEstimateTaskCredits(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	project, err := getProject(ctx)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	createReq, err := parseEstimateRequest(req)
	if err != nil {
		return taskToolError(err), nil
	}
	view, err := raw_task.EstimateForProject(ctx, project, createReq)
	if err != nil {
		return structuredToolError(raw_task.PrepareError(err)), nil
	}
	return jsonToolResult(view)
}

func handleGetCostLevel(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	_ = req
	project, err := getProject(ctx)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	reloaded, err := service.ReloadProjectByID(ctx, config.GetDB(), project.ID)
	if err != nil {
		return nil, err
	}
	return jsonToolResult(service.ProjectCostLevelViewFromProject(reloaded))
}

func handleSetCostLevel(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	project, err := getProject(ctx)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	update := service.ProjectCostLevelUpdate{}
	if mode := strings.TrimSpace(req.GetString("cost_level_mode", "")); mode != "" {
		update.CostLevelMode = &mode
	}
	if priority := strings.TrimSpace(req.GetString("priority_gwei", "")); priority != "" {
		update.PriorityGwei = &priority
	}
	if maxCredits := strings.TrimSpace(req.GetString("auto_max_credits_per_task", "")); maxCredits != "" {
		update.AutoMaxCreditsPerTask = &maxCredits
	}
	if raw, ok := req.GetArguments()["auto_queue_position"]; ok && raw != nil {
		pos, parseErr := intArg(raw)
		if parseErr != nil {
			return structuredToolError(service.CostLevelError(&service.CostLevelFieldError{Field: "auto_queue_position"})), nil
		}
		update.AutoQueuePosition = &pos
	}

	updated, fieldErr, err := service.UpdateProjectCostLevelAndSave(
		ctx,
		config.GetDB(),
		project,
		update,
	)
	if fieldErr != nil {
		return structuredToolError(service.CostLevelError(fieldErr)), nil
	}
	if err != nil {
		return nil, err
	}
	return jsonToolResult(service.ProjectCostLevelViewFromProject(updated))
}

func handleGetCostLevelHints(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	_ = req
	if _, err := getProject(ctx); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	hints, err := service.BuildCostLevelHints()
	if err != nil {
		return nil, err
	}
	return jsonToolResult(hints)
}

func handleGuideResource(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
	_ = ctx
	path, ok := guideFiles[req.Params.URI]
	if !ok {
		return nil, fmt.Errorf("unknown resource %s", req.Params.URI)
	}
	text, err := readGuideFile(path)
	if err != nil {
		return nil, err
	}
	return []mcp.ResourceContents{
		mcp.TextResourceContents{
			URI:      req.Params.URI,
			MIMEType: "text/markdown",
			Text:     text,
		},
	}, nil
}

func handleRunTaskPrompt(ctx context.Context, req mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	_ = ctx
	userRequest := ""
	if req.Params.Arguments != nil {
		userRequest = req.Params.Arguments["user_request"]
	}
	text, err := renderPromptTemplate(req.Params.Name, userRequest)
	if err != nil {
		return nil, err
	}
	titles := map[string]string{
		"run_llm_task":   "Run one LLM Raw Task",
		"run_image_task": "Run one Image Raw Task",
		"run_video_task": "Run one Video Raw Task",
	}
	return mcp.NewGetPromptResult(
		titles[req.Params.Name],
		[]mcp.PromptMessage{
			mcp.NewPromptMessage(mcp.RoleUser, mcp.NewTextContent(text)),
		},
	), nil
}

func parseCreateRequest(req mcp.CallToolRequest) (raw_task.CreateTaskRequest, error) {
	out, err := parseEstimateRequest(req)
	if err != nil {
		return raw_task.CreateTaskRequest{}, err
	}
	if raw, ok := req.GetArguments()["queue_timeout"]; ok && raw != nil {
		v, err := intArg(raw)
		if err != nil || v <= 0 {
			return raw_task.CreateTaskRequest{}, service.RequestError("invalid_queue_timeout")
		}
		timeout := uint64(v)
		out.QueueTimeout = &timeout
	}
	return out, nil
}

func parseEstimateRequest(req mcp.CallToolRequest) (raw_task.CreateTaskRequest, error) {
	taskArgs := strings.TrimSpace(req.GetString("task_args", ""))
	if taskArgs == "" {
		return raw_task.CreateTaskRequest{}, service.ValidationError("task_args_invalid", "task_args is required")
	}
	taskTypeNum, err := req.RequireFloat("task_type")
	if err != nil {
		return raw_task.CreateTaskRequest{}, service.RequestError("invalid_task_type")
	}
	taskType := models.TaskType(int(taskTypeNum))
	out := raw_task.CreateTaskRequest{
		TaskArgs: taskArgs,
		TaskType: &taskType,
	}
	if v := req.GetFloat("min_vram", 0); v > 0 {
		minVram := uint64(v)
		out.MinVram = &minVram
	}
	return out, nil
}

func parseIDList(raw string) ([]uint, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("client_task_ids_json is required")
	}
	var ids []uint
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, errors.New("client_task_ids_json must be a JSON array of numbers")
	}
	return ids, nil
}

func intArg(raw any) (int, error) {
	switch v := raw.(type) {
	case float64:
		if float64(int(v)) != v {
			return 0, errors.New("not an integer")
		}
		return int(v), nil
	case int:
		return v, nil
	case int64:
		return int(v), nil
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			return 0, err
		}
		return int(n), nil
	default:
		return 0, fmt.Errorf("not an integer")
	}
}

func jsonToolResult(v any) (*mcp.CallToolResult, error) {
	body, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return mcp.NewToolResultText(string(body)), nil
}

func structuredToolError(failure *service.APIError) *mcp.CallToolResult {
	data, err := json.Marshal(map[string]any{"error": failure})
	if err != nil {
		return mcp.NewToolResultError(failure.Message)
	}
	return mcp.NewToolResultError(string(data))
}

func taskToolError(err error) *mcp.CallToolResult {
	var failure *service.APIError
	switch {
	case errors.As(err, &failure):
		return structuredToolError(failure)
	case errors.Is(err, raw_task.ErrInvalidBatchSize):
		return structuredToolError(service.RequestError("invalid_batch_size"))
	case errors.Is(err, raw_task.ErrTaskNotFound), errors.Is(err, service.ErrRawTaskAbortNotFound):
		return structuredToolError(service.RequestError("task_not_found"))
	case errors.Is(err, raw_task.ErrTaskNotLLM):
		return structuredToolError(service.RequestError("result_type_mismatch"))
	case errors.Is(err, raw_task.ErrTaskFailed):
		return structuredToolError(service.RequestError("task_failed"))
	case errors.Is(err, raw_task.ErrTaskNotSuccess):
		return structuredToolError(service.RequestError("task_not_ready"))
	case errors.Is(err, service.ErrRawTaskAbortAlreadyComplete), errors.Is(err, service.ErrRawTaskAbortNotCancellable):
		return structuredToolError(service.RequestError("not_cancellable"))
	case errors.Is(err, service.ErrRawTaskAbortTemporary):
		return structuredToolError(service.RequestError("temporary_error"))
	default:
		log.Errorf("Task tool failed: %v", err)
		return structuredToolError(service.RequestError("internal_server_error"))
	}
}
