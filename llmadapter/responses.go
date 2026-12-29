package llmadapter

import (
	"crynux_as/config"
	"crynux_as/models"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	ResponsesStatusQueued     = "queued"
	ResponsesStatusInProgress = "in_progress"
	ResponsesStatusCompleted  = "completed"
	ResponsesStatusFailed     = "failed"
)

var responsesUnsupportedFields = []string{
	"stream",
	"conversation",
	"cancel",
	"delete",
}

/* Request */

type ResponsesRequest struct {
	Model              string                   `json:"model"`
	Input              ResponsesInput           `json:"input"`
	Instructions       string                   `json:"instructions"`
	PreviousResponseID string                   `json:"previous_response_id"`
	Tools              []map[string]interface{} `json:"tools"`
	Background         bool                     `json:"background"`
	MaxOutputTokens    *int                     `json:"max_output_tokens"`
	Temperature        *float64                 `json:"temperature"`
	TopP               *float64                 `json:"top_p"`
	Stop               ResponsesStop            `json:"stop"`
	Seed               *int                     `json:"seed"`
	ToolChoice         any                      `json:"tool_choice"`
	Text               ResponsesText            `json:"text"`
	ResponseFormat     map[string]interface{}   `json:"-"`
	ChatTemplateKwargs map[string]interface{}   `json:"chat_template_kwargs"`
	Reasoning          *ResponsesReasoning      `json:"reasoning"`
	VramLimit          *uint64                  `json:"vram_limit"`
	QueueTimeout       *uint64                  `json:"queue_timeout"`
	Dtype              string                   `json:"dtype"`
	HasDtype           bool                     `json:"-"`
	QuantizationConfig json.RawMessage          `json:"quantization_config"`
}

type ResponsesReasoning struct {
	Effort string `json:"effort"`
}

type ResponsesText struct {
	Format any `json:"format"`
}

type ResponsesInput struct {
	Text  *string
	Items []ResponsesInputItem
}

func (i *ResponsesInput) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return fmt.Errorf("input is required")
	}

	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		i.Text = &text
		i.Items = nil
		return nil
	}

	var items []ResponsesInputItem
	if err := json.Unmarshal(data, &items); err == nil {
		i.Text = nil
		i.Items = items
		return nil
	}

	return fmt.Errorf("input must be a string or an array of input items")
}

type ResponsesInputItem struct {
	Type      string          `json:"type"`
	Role      string          `json:"role,omitempty"`
	Content   json.RawMessage `json:"content,omitempty"`
	CallID    string          `json:"call_id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Arguments string          `json:"arguments,omitempty"`
	Output    string          `json:"output,omitempty"`
}

type ResponsesStop struct {
	Strings []string
}

func (s *ResponsesStop) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil
	}
	var str string
	if err := json.Unmarshal(data, &str); err == nil {
		s.Strings = []string{str}
		return nil
	}
	var arr []string
	if err := json.Unmarshal(data, &arr); err == nil {
		s.Strings = arr
		return nil
	}
	return fmt.Errorf("stop must be a string or array of strings")
}

/* Response */

type ResponsesAPIObject struct {
	ID         string                `json:"id"`
	Object     string                `json:"object"`
	CreatedAt  int64                 `json:"created_at"`
	Status     string                `json:"status"`
	Model      string                `json:"model"`
	Output     []ResponsesOutputItem `json:"output,omitempty"`
	Background bool                  `json:"background,omitempty"`
	Usage      *ResponsesUsage       `json:"usage,omitempty"`
	Error      *ResponsesAPIError    `json:"error,omitempty"`
}

type ResponsesOutputItem struct {
	Type      string                 `json:"type"`
	ID        string                 `json:"id,omitempty"`
	Role      string                 `json:"role,omitempty"`
	Status    string                 `json:"status,omitempty"`
	Content   []ResponsesContentPart `json:"content,omitempty"`
	CallID    string                 `json:"call_id,omitempty"`
	Name      string                 `json:"name,omitempty"`
	Arguments string                 `json:"arguments,omitempty"`
}

type ResponsesContentPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type ResponsesUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

type ResponsesAPIError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    string `json:"code,omitempty"`
}

/* Meta */

type ResponsesMeta struct {
	Model           string
	Background      bool
	MaxOutputTokens *int
	VramLimit       *uint64
}

type ResponsesObjectParams struct {
	ID         string
	Model      string
	CreatedAt  int64
	Status     string
	Background bool
	Error      *ResponsesAPIError
}

// ParseResponsesRequest parses a Responses API request body and rejects unsupported fields.
func ParseResponsesRequest(body []byte) (ResponsesRequest, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return ResponsesRequest{}, newValidationError("", "invalid JSON body")
	}
	if _, exists := raw["structured_outputs"]; exists {
		return ResponsesRequest{}, newValidationError("structured_outputs", "is not supported")
	}

	for _, field := range responsesUnsupportedFields {
		if value, ok := raw[field]; ok && !isJSONNull(value) {
			if field == "stream" {
				var stream bool
				if json.Unmarshal(value, &stream) == nil && stream {
					return ResponsesRequest{}, newValidationError(field, "streaming is not supported")
				}
				continue
			}
			return ResponsesRequest{}, newValidationError(field, "is not supported")
		}
	}

	var req ResponsesRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return ResponsesRequest{}, newValidationError("", "invalid JSON body")
	}
	req.HasDtype, req.Dtype = parseRequestDtype(raw)
	req.Model = NormalizeModelID(req.Model)
	if err := ValidateHuggingFaceModelID(req.Model); err != nil {
		return ResponsesRequest{}, err
	}
	if req.Input.Text == nil && len(req.Input.Items) == 0 {
		return ResponsesRequest{}, newValidationError("input", "input is required")
	}

	tools, err := normalizeResponsesTools(req.Tools)
	if err != nil {
		return ResponsesRequest{}, err
	}
	req.Tools = tools
	toolChoice, err := normalizeToolChoice(req.ToolChoice, tools, true)
	if err != nil {
		return ResponsesRequest{}, err
	}
	req.ToolChoice = toolChoice
	responseFormat, err := normalizeResponsesTextFormat(req.Text.Format)
	if err != nil {
		return ResponsesRequest{}, err
	}
	req.ResponseFormat = responseFormat

	if err := validateResponsesInputItems(req.Input.Items); err != nil {
		return ResponsesRequest{}, err
	}
	if req.Reasoning != nil {
		effort, err := ValidateReasoningEffort("reasoning.effort", req.Reasoning.Effort)
		if err != nil {
			return ResponsesRequest{}, err
		}
		req.Reasoning.Effort = effort
	}

	return req, nil
}

func validateResponsesInputItems(items []ResponsesInputItem) error {
	for i, item := range items {
		itemType, err := resolveResponsesInputItemType(i, item)
		if err != nil {
			return err
		}
		switch itemType {
		case "message", "function_call", "function_call_output":
			continue
		default:
			return newValidationError("input", fmt.Sprintf("unsupported input item type %q at index %d", item.Type, i))
		}
	}
	return nil
}

// resolveResponsesInputItemType returns the effective Responses input item type.
// An omitted type with a non-empty role is treated as OpenAI EasyInputMessage ("message").
func resolveResponsesInputItemType(index int, item ResponsesInputItem) (string, error) {
	if item.Type != "" {
		return item.Type, nil
	}
	if item.Role == "" {
		return "", newValidationError("input", fmt.Sprintf("unsupported input item type %q at index %d", item.Type, index))
	}
	return "message", nil
}

// BuildResponsesTaskArgs converts a parsed Responses request into canonical task args JSON.
func BuildResponsesTaskArgs(req ResponsesRequest, defaultMaxTokens int) (taskArgsJSON string, err error) {
	return BuildResponsesTaskArgsWithHistory(req, nil, defaultMaxTokens)
}

// BuildResponsesTaskArgsWithHistory converts a Responses request plus prior history
// messages into canonical task args JSON. Previous instructions are not inherited;
// only req.Instructions is applied for this call.
func BuildResponsesTaskArgsWithHistory(req ResponsesRequest, history []models.Message, defaultMaxTokens int) (taskArgsJSON string, err error) {
	currentMessages, err := responsesInputToMessages(req.Instructions, req.Input)
	if err != nil {
		return "", err
	}
	messages := make([]models.Message, 0, len(history)+len(currentMessages))
	messages = append(messages, history...)
	messages = append(messages, currentMessages...)

	var maxTokens *int
	if req.MaxOutputTokens != nil {
		maxTokens = req.MaxOutputTokens
	}

	generationConfig := buildGenerationConfig(chatGenerationParams{
		N:                   1,
		MaxTokens:           maxTokens,
		MaxCompletionTokens: maxTokens,
		DefaultMaxTokens:    defaultMaxTokens,
		TopP:                req.TopP,
		Stop:                req.Stop.Strings,
	})

	reasoningEffort := ""
	if req.Reasoning != nil {
		reasoningEffort = req.Reasoning.Effort
	}

	taskArgs := models.GPTTaskArgs{
		Version:            config.GetConfig().TaskVersions.LLM,
		Model:              req.Model,
		Messages:           messages,
		Tools:              req.Tools,
		ToolChoice:         req.ToolChoice,
		ResponseFormat:     req.ResponseFormat,
		GenerationConfig:   generationConfig,
		TemplateArgs:       buildTemplateArgs(req.ChatTemplateKwargs, reasoningEffort),
		QuantizationConfig: req.QuantizationConfig,
	}
	if req.HasDtype && req.Dtype != "" {
		taskArgs.DType = models.DType(req.Dtype)
	}

	taskMessages, err := BuildTemplateToolCallMessages(req.Model, crynuxTaskMessages(messages))
	if err != nil {
		return "", newValidationError("input", err.Error())
	}
	taskArgsPayload := buildLLMTaskArgsPayload(taskArgs, taskMessages, req.Seed)
	taskArgsBytes, err := json.Marshal(taskArgsPayload)
	if err != nil {
		return "", fmt.Errorf("failed to marshal task args: %w", err)
	}

	return string(taskArgsBytes), nil
}

// BuildResponsesHistoryFromPreviousJob builds chat history from a previous Responses
// job's stored task args and raw result. Leading system messages from that job's
// instructions are removed so the current request can supply its own instructions.
// Crynux jobs store GPTTaskArgs + GPTTaskResponse. Provider jobs store an expanded
// Responses request body + a public Responses result object.
func BuildResponsesHistoryFromPreviousJob(responseID string, taskArgsJSON string, rawResultJSON string) ([]models.Message, error) {
	if isCrynuxResponsesTaskArgs(taskArgsJSON) {
		var payload models.GPTTaskArgs
		if err := json.Unmarshal([]byte(taskArgsJSON), &payload); err != nil {
			return nil, newValidationError("previous_response_id", "previous response is invalid")
		}
		history := stripLeadingSystemMessages(payload.Messages)

		var raw models.GPTTaskResponse
		if err := json.Unmarshal([]byte(rawResultJSON), &raw); err != nil {
			return nil, newValidationError("previous_response_id", "previous response is invalid")
		}
		assistantMessages, err := rawResponseToHistoryMessages(responseID, &raw, &payload)
		if err != nil {
			return nil, err
		}
		history = append(history, assistantMessages...)
		if len(history) == 0 {
			return nil, newValidationError("previous_response_id", "previous response is invalid")
		}
		return history, nil
	}
	return buildProviderResponsesHistory(responseID, taskArgsJSON, rawResultJSON)
}

func isCrynuxResponsesTaskArgs(taskArgsJSON string) bool {
	var probe struct {
		Version  string          `json:"version"`
		Messages json.RawMessage `json:"messages"`
		Input    json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal([]byte(taskArgsJSON), &probe); err != nil {
		return false
	}
	hasMessages := len(probe.Messages) > 0 && string(probe.Messages) != "null"
	hasInput := len(probe.Input) > 0 && string(probe.Input) != "null"
	if hasMessages && !hasInput {
		return true
	}
	return strings.TrimSpace(probe.Version) != "" && hasMessages
}

func buildProviderResponsesHistory(responseID string, taskArgsJSON string, rawResultJSON string) ([]models.Message, error) {
	var req struct {
		Instructions string         `json:"instructions"`
		Input        ResponsesInput `json:"input"`
	}
	if err := json.Unmarshal([]byte(taskArgsJSON), &req); err != nil {
		return nil, newValidationError("previous_response_id", "previous response is invalid")
	}
	history, err := responsesInputToMessages(req.Instructions, req.Input)
	if err != nil {
		return nil, newValidationError("previous_response_id", "previous response is invalid")
	}
	history = stripLeadingSystemMessages(history)

	assistantMessages, err := providerResponsesResultToHistoryMessages(responseID, rawResultJSON)
	if err != nil {
		return nil, err
	}
	history = append(history, assistantMessages...)
	if len(history) == 0 {
		return nil, newValidationError("previous_response_id", "previous response is invalid")
	}
	return history, nil
}

func providerResponsesResultToHistoryMessages(responseID string, rawResultJSON string) ([]models.Message, error) {
	var result struct {
		Output []struct {
			Type      string `json:"type"`
			ID        string `json:"id"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			Content   []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if err := json.Unmarshal([]byte(rawResultJSON), &result); err != nil {
		return nil, newValidationError("previous_response_id", "previous response is invalid")
	}
	var contentParts []string
	var toolCalls []models.ToolCall
	for _, item := range result.Output {
		switch item.Type {
		case "message":
			for _, part := range item.Content {
				if part.Type == "output_text" && part.Text != "" {
					contentParts = append(contentParts, part.Text)
				}
			}
		case "function_call":
			callID := item.CallID
			if callID == "" {
				callID = item.ID
			}
			if callID == "" {
				callID = fmt.Sprintf("call_%s_%d", responseID, len(toolCalls))
			}
			toolCalls = append(toolCalls, models.ToolCall{
				Id:   callID,
				Type: "function",
				Function: models.FunctionCall{
					Name:      item.Name,
					Arguments: item.Arguments,
				},
			})
		}
	}
	msg := models.Message{Role: models.LLMRoleAssistant}
	if len(contentParts) > 0 {
		msg.Content = strings.Join(contentParts, "")
	}
	if len(toolCalls) > 0 {
		msg.ToolCalls = toolCalls
	}
	if msg.Content == nil && len(msg.ToolCalls) == 0 {
		msg.Content = ""
	}
	return []models.Message{msg}, nil
}

// MessagesToResponsesInputItems converts chat history messages into Responses input items.
func MessagesToResponsesInputItems(messages []models.Message) ([]map[string]any, error) {
	items := make([]map[string]any, 0, len(messages))
	for _, msg := range messages {
		switch msg.Role {
		case models.LLMRoleSystem:
			// System/instructions are not inherited into input items.
			continue
		case models.LLMRoleUser:
			content, err := userMessageToResponsesContent(msg.Content)
			if err != nil {
				return nil, err
			}
			items = append(items, map[string]any{
				"type":    "message",
				"role":    "user",
				"content": content,
			})
		case models.LLMRoleAssistant:
			text := messageContentToString(msg.Content)
			if text != "" || len(msg.ToolCalls) == 0 {
				items = append(items, map[string]any{
					"type":    "message",
					"role":    "assistant",
					"content": text,
				})
			}
			for _, tc := range msg.ToolCalls {
				items = append(items, map[string]any{
					"type":      "function_call",
					"call_id":   tc.Id,
					"name":      tc.Function.Name,
					"arguments": tc.Function.Arguments,
				})
			}
		case models.LLMRoleTool:
			items = append(items, map[string]any{
				"type":    "function_call_output",
				"call_id": msg.ToolCallID,
				"output":  messageContentToString(msg.Content),
			})
		default:
			return nil, newValidationError("previous_response_id", "previous response is invalid")
		}
	}
	return items, nil
}

// userMessageToResponsesContent converts user content into a Responses input
// content value. Image blocks become ordered input_image data URLs. Blocks
// without a stored MIME type, such as Crynux history, use the MIME type sniffed
// from the payload.
func userMessageToResponsesContent(content any) (any, error) {
	blocks, ok, err := messageContentBlocks(content)
	if err != nil {
		return nil, newValidationError("previous_response_id", "previous response is invalid")
	}
	if !ok {
		return messageContentToString(content), nil
	}
	parts := make([]map[string]any, 0, len(blocks))
	for _, block := range blocks {
		switch block.Type {
		case "text":
			parts = append(parts, map[string]any{"type": "input_text", "text": block.Text})
		case "image":
			mimeType := block.MimeType
			if mimeType == "" {
				mimeType, err = DetectImageMIMEType(block.Base64)
				if err != nil {
					return nil, newValidationError("input", fmt.Sprintf("image content: %v", err))
				}
			}
			part := map[string]any{
				"type":      "input_image",
				"image_url": FormatImageDataURL(mimeType, block.Base64),
			}
			if block.Detail != "" {
				part["detail"] = block.Detail
			}
			parts = append(parts, part)
		default:
			return nil, newValidationError("previous_response_id", "previous response is invalid")
		}
	}
	return parts, nil
}

// ExpandProviderResponsesRequest expands previous_response_id history into input
// and removes previous_response_id from the request body.
func ExpandProviderResponsesRequest(body []byte, history []models.Message) ([]byte, error) {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, newValidationError("", "invalid JSON body")
	}
	delete(payload, "previous_response_id")

	historyItems, err := MessagesToResponsesInputItems(history)
	if err != nil {
		return nil, err
	}

	var currentInput ResponsesInput
	if raw, ok := payload["input"]; ok {
		if err := json.Unmarshal(raw, &currentInput); err != nil {
			return nil, newValidationError("input", "input must be a string or an array of input items")
		}
	} else {
		return nil, newValidationError("input", "input is required")
	}

	currentMessages, err := responsesInputToMessages("", currentInput)
	if err != nil {
		return nil, err
	}
	currentItems, err := MessagesToResponsesInputItems(currentMessages)
	if err != nil {
		return nil, err
	}
	merged := make([]map[string]any, 0, len(historyItems)+len(currentItems))
	merged = append(merged, historyItems...)
	merged = append(merged, currentItems...)
	mergedRaw, err := json.Marshal(merged)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal expanded input: %w", err)
	}
	payload["input"] = mergedRaw
	return json.Marshal(payload)
}

func stripLeadingSystemMessages(messages []models.Message) []models.Message {
	start := 0
	for start < len(messages) && messages[start].Role == models.LLMRoleSystem {
		start++
	}
	if start == 0 {
		return append([]models.Message(nil), messages...)
	}
	return append([]models.Message(nil), messages[start:]...)
}

func rawResponseToHistoryMessages(responseID string, raw *models.GPTTaskResponse, taskArgs *models.GPTTaskArgs) ([]models.Message, error) {
	if raw == nil || len(raw.Choices) == 0 {
		return nil, newValidationError("previous_response_id", "previous response is invalid")
	}
	choice := raw.Choices[0]
	content := messageContentToString(choice.Message.Content)
	cleanContent, parsedToolCalls := NormalizeAssistantContentForTask(content, taskArgs)

	msg := models.Message{
		Role: models.LLMRoleAssistant,
	}
	if cleanContent != "" {
		msg.Content = cleanContent
	}
	if len(choice.Message.ToolCalls) > 0 {
		msg.ToolCalls = append([]models.ToolCall(nil), choice.Message.ToolCalls...)
	} else if len(parsedToolCalls) > 0 {
		msg.ToolCalls = make([]models.ToolCall, 0, len(parsedToolCalls))
		for i, toolCall := range parsedToolCalls {
			msg.ToolCalls = append(msg.ToolCalls, models.ToolCall{
				Id:   fmt.Sprintf("call_%s_%d", responseID, i),
				Type: "function",
				Function: models.FunctionCall{
					Name:      toolCall.Name,
					Arguments: toolCall.Arguments,
				},
			})
		}
	}
	if msg.Content == nil && len(msg.ToolCalls) == 0 {
		msg.Content = ""
	}
	return []models.Message{msg}, nil
}

// FormatResponsesPendingObject returns a queued or in_progress Responses object.
func FormatResponsesPendingObject(params ResponsesObjectParams) ([]byte, error) {
	obj := ResponsesAPIObject{
		ID:         params.ID,
		Object:     "response",
		CreatedAt:  params.CreatedAt,
		Status:     params.Status,
		Model:      params.Model,
		Background: params.Background,
		Output:     []ResponsesOutputItem{},
	}
	return json.Marshal(obj)
}

// FormatResponsesObject returns a completed or failed Responses object from raw GPT task output.
func FormatResponsesObject(params ResponsesObjectParams, raw *models.GPTTaskResponse) ([]byte, error) {
	return FormatResponsesObjectWithTaskArgs(params, raw, nil)
}

// FormatResponsesObjectWithTaskArgs converts raw output using the canonical request contract.
func FormatResponsesObjectWithTaskArgs(params ResponsesObjectParams, raw *models.GPTTaskResponse, taskArgs *models.GPTTaskArgs) ([]byte, error) {
	obj := ResponsesAPIObject{
		ID:         params.ID,
		Object:     "response",
		CreatedAt:  params.CreatedAt,
		Status:     params.Status,
		Model:      params.Model,
		Background: params.Background,
		Error:      params.Error,
	}

	if params.Status == ResponsesStatusFailed {
		if obj.Error == nil {
			obj.Error = &ResponsesAPIError{
				Message: "task failed",
				Type:    "server_error",
			}
		}
		return json.Marshal(obj)
	}

	if raw == nil {
		return nil, fmt.Errorf("gpt task response is required for completed response")
	}

	output, err := rawResponseToOutputItems(params.ID, raw, taskArgs)
	if err != nil {
		return nil, err
	}
	obj.Output = output
	obj.Usage = &ResponsesUsage{
		InputTokens:  raw.Usage.PromptTokens,
		OutputTokens: raw.Usage.CompletionTokens,
		TotalTokens:  raw.Usage.TotalTokens,
	}
	return json.Marshal(obj)
}

func rawResponseToOutputItems(responseID string, raw *models.GPTTaskResponse, taskArgs *models.GPTTaskArgs) ([]ResponsesOutputItem, error) {
	if len(raw.Choices) == 0 {
		return []ResponsesOutputItem{}, nil
	}

	choice := raw.Choices[0]
	content := messageContentToString(choice.Message.Content)
	cleanContent, parsedToolCalls := NormalizeAssistantContentForTask(content, taskArgs)

	output := make([]ResponsesOutputItem, 0, 1+len(parsedToolCalls))
	if cleanContent != "" || len(parsedToolCalls) == 0 {
		output = append(output, ResponsesOutputItem{
			Type:   "message",
			ID:     fmt.Sprintf("msg_%s", responseID),
			Role:   "assistant",
			Status: "completed",
			Content: []ResponsesContentPart{{
				Type: "output_text",
				Text: cleanContent,
			}},
		})
	}

	for i, toolCall := range parsedToolCalls {
		output = append(output, ResponsesOutputItem{
			Type:      "function_call",
			ID:        fmt.Sprintf("fc_%s_%d", responseID, i),
			CallID:    fmt.Sprintf("call_%s_%d", responseID, i),
			Name:      toolCall.Name,
			Arguments: toolCall.Arguments,
			Status:    "completed",
		})
	}

	if len(choice.Message.ToolCalls) > 0 && len(parsedToolCalls) == 0 {
		for i, toolCall := range choice.Message.ToolCalls {
			output = append(output, ResponsesOutputItem{
				Type:      "function_call",
				ID:        fmt.Sprintf("fc_%s_%d", responseID, i),
				CallID:    toolCall.Id,
				Name:      toolCall.Function.Name,
				Arguments: toolCall.Function.Arguments,
				Status:    "completed",
			})
		}
	}

	return output, nil
}

func responsesInputToMessages(instructions string, input ResponsesInput) ([]models.Message, error) {
	messages := make([]models.Message, 0)
	if strings.TrimSpace(instructions) != "" {
		messages = append(messages, models.Message{
			Role:    models.LLMRoleSystem,
			Content: instructions,
		})
	}

	if input.Text != nil {
		messages = append(messages, models.Message{
			Role:    models.LLMRoleUser,
			Content: *input.Text,
		})
		return messages, nil
	}

	for i, item := range input.Items {
		itemType, err := resolveResponsesInputItemType(i, item)
		if err != nil {
			return nil, err
		}
		switch itemType {
		case "message":
			msg, err := responsesMessageItemToMessage(i, item)
			if err != nil {
				return nil, err
			}
			messages = append(messages, msg)
		case "function_call":
			msg, err := responsesFunctionCallItemToMessage(i, item)
			if err != nil {
				return nil, err
			}
			messages = append(messages, msg)
		case "function_call_output":
			msg, err := responsesFunctionCallOutputItemToMessage(i, item)
			if err != nil {
				return nil, err
			}
			messages = append(messages, msg)
		default:
			return nil, newValidationError("input", fmt.Sprintf("unsupported input item type %q at index %d", item.Type, i))
		}
	}

	if len(messages) == 0 {
		return nil, newValidationError("input", "input must contain at least one message")
	}
	return messages, nil
}

func responsesMessageItemToMessage(index int, item ResponsesInputItem) (models.Message, error) {
	role := responsesRoleToLLMRole(item.Role)
	if role == "" {
		return models.Message{}, newValidationError("input", fmt.Sprintf("input[%d].role is required for message items", index))
	}

	content, err := parseResponsesMessageContent(index, item.Content)
	if err != nil {
		return models.Message{}, err
	}

	return models.Message{
		Role:    role,
		Content: content,
	}, nil
}

func responsesFunctionCallItemToMessage(index int, item ResponsesInputItem) (models.Message, error) {
	if item.CallID == "" {
		return models.Message{}, newValidationError("input", fmt.Sprintf("input[%d].call_id is required for function_call items", index))
	}
	if item.Name == "" {
		return models.Message{}, newValidationError("input", fmt.Sprintf("input[%d].name is required for function_call items", index))
	}

	return models.Message{
		Role: models.LLMRoleAssistant,
		ToolCalls: []models.ToolCall{{
			Id:   item.CallID,
			Type: "function",
			Function: models.FunctionCall{
				Name:      item.Name,
				Arguments: item.Arguments,
			},
		}},
	}, nil
}

func responsesFunctionCallOutputItemToMessage(index int, item ResponsesInputItem) (models.Message, error) {
	if item.CallID == "" {
		return models.Message{}, newValidationError("input", fmt.Sprintf("input[%d].call_id is required for function_call_output items", index))
	}

	return models.Message{
		Role:       models.LLMRoleTool,
		ToolCallID: item.CallID,
		Content:    item.Output,
	}, nil
}

func parseResponsesMessageContent(index int, raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return nil, newValidationError("input", fmt.Sprintf("input[%d].content is required for message items", index))
	}

	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, nil
	}

	var parts []responsesContentInputPart
	if err := json.Unmarshal(raw, &parts); err == nil {
		blocks := make([]models.MessageContentBlock, 0, len(parts))
		for partIndex, part := range parts {
			switch part.Type {
			case "input_text":
				if part.Text == "" {
					return nil, newValidationError("input", fmt.Sprintf("input[%d].content[%d].text is required", index, partIndex))
				}
				blocks = append(blocks, models.MessageContentBlock{Type: "text", Text: part.Text})
			case "input_image":
				if part.ImageURL == "" {
					return nil, newValidationError("input", fmt.Sprintf("input[%d].content[%d].image_url is required", index, partIndex))
				}
				parsed, err := ParseImageDataURL(part.ImageURL)
				if err != nil {
					return nil, newValidationError("input", fmt.Sprintf("input[%d].content[%d]: %v", index, partIndex, err))
				}
				blocks = append(blocks, models.MessageContentBlock{
					Type:     "image",
					Base64:   parsed.Data,
					MimeType: parsed.MIMEType,
					Detail:   part.Detail,
				})
			default:
				return nil, newValidationError("input", fmt.Sprintf("input[%d].content[%d]: unsupported type %q", index, partIndex, part.Type))
			}
		}
		if len(blocks) == 0 {
			return nil, newValidationError("input", fmt.Sprintf("input[%d].content must not be empty", index))
		}
		return blocks, nil
	}

	return nil, newValidationError("input", fmt.Sprintf("input[%d].content must be a string or content array", index))
}

type responsesContentInputPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

func responsesRoleToLLMRole(role string) models.LLMRole {
	switch role {
	case "system", "developer":
		return models.LLMRoleSystem
	case "user":
		return models.LLMRoleUser
	case "assistant":
		return models.LLMRoleAssistant
	case "tool":
		return models.LLMRoleTool
	default:
		return ""
	}
}

func isJSONNull(raw json.RawMessage) bool {
	return string(raw) == "null"
}
