package service

import (
	"crynux_as/llmadapter"
	"errors"
)

type APIError struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Param   string `json:"param,omitempty"`
}

func (e *APIError) Error() string { return e.Message }

// RequestError returns a fresh error so per-request details cannot leak across requests.
func RequestError(code string) *APIError {
	e := &APIError{Type: "invalid_request_error", Code: code}
	switch code {
	case "invalid_credentials":
		e.Message = "Check your API Base URL and API Key."
	case "project_disabled":
		e.Message = "This project is disabled. Enable it in Crynux AS or use another project."
	case "invalid_request_body":
		e.Message = "Check the request body and try again."
	case "request_too_large":
		e.Message = "Reduce the request size and try again."
	case "invalid_batch_size":
		e.Message = "Submit between 1 and 100 items per batch."
	case "invalid_task_type":
		e.Message = "Set task_type to 0 (image), 1 (LLM), or 3 (video)."
	case "invalid_queue_timeout":
		e.Message = "Set queue_timeout to a positive number of seconds."
	case "unsupported_model":
		e.Message = "Choose a model that supports this endpoint."
	case "model_not_ready":
		e.Param = "model"
		e.Message = ModelNotReadyMessage()
	case "insufficient_credits":
		e.Type = "insufficient_quota"
		e.Message = "You don't have enough available Credits for this task. Add more Credits or reduce the workload."
	case "cost_level_too_low":
		e.Message = "Increase your Cost Level to meet the minimum required for this task."
	case "max_credits_exceeded":
		e.Message = "The estimated cost exceeds your Max Credits per task. Lower your Cost Level or increase Max Credits per task."
	case "max_credits_too_low":
		e.Message = "Increase Max Credits per task to meet the minimum required for this task."
	case "timeout":
		e.Type = "timeout"
		e.Message = "The request timed out."
	case "invalid_task_id":
		e.Message = "Enter a valid task ID."
	case "task_not_found":
		e.Message = "Task not found."
	case "invalid_image_index":
		e.Message = "Enter a valid image index."
	case "task_not_ready":
		e.Message = "Your task is still running. Check again later."
	case "task_failed":
		e.Message = "This task failed. Check the task status for details."
	case "result_type_mismatch":
		e.Message = "Use the correct result endpoint for this task type."
	case "not_cancellable":
		e.Message = "This task can no longer be cancelled."
	case "temporary_error":
		e.Type = "server_error"
		e.Message = "Check the task status before trying to cancel again."
	case "result_download_failed":
		e.Type = "server_error"
		e.Message = "We couldn't retrieve your result. Try downloading it again later."
	case "invalid_response_id":
		e.Message = "Provide a response ID."
	case "response_not_found":
		e.Message = "Response not found."
	case "invalid_previous_response_id":
		e.Message = "Check previous_response_id and try again."
	default:
		e.Type = "server_error"
		e.Code = "internal_server_error"
		e.Message = "Something went wrong on our end. Please try again later."
	}
	return e
}

// ValidationError accepts only user-facing validation details.
func ValidationError(code, detail string) *APIError {
	if code == "task_args_invalid" {
		detail = invalidTaskMessageFor(detail)
	}
	return &APIError{Type: "invalid_request_error", Code: code, Message: detail}
}

func FeeError(err error) *APIError {
	switch {
	case errors.Is(err, ErrTaskFeeBelowMinimum):
		return RequestError("cost_level_too_low")
	case errors.Is(err, ErrAutoMaxCreditsInsufficient):
		return RequestError("max_credits_too_low")
	case errors.Is(err, ErrMaxCreditsExceeded):
		return RequestError("max_credits_exceeded")
	case errors.Is(err, ErrInsufficientBalance):
		return RequestError("insufficient_credits")
	}
	return nil
}

func JobAPIError(reason uint8, report *string) *llmadapter.ResponsesAPIError {
	code, message := TaskFailure(reason, report)
	typ := "server_error"
	switch code {
	case "task_args_invalid", "model_not_allowed", "creator_cancelled":
		typ = "invalid_request_error"
	case "queue_timeout", "execution_timeout":
		typ = "timeout"
	}
	return &llmadapter.ResponsesAPIError{Type: typ, Code: code, Message: message}
}

// AdapterError maps public OpenAI validation errors without exposing internal failures.
func AdapterError(err error) *APIError {
	var v *llmadapter.ValidationError
	if !errors.As(err, &v) {
		return RequestError("internal_server_error")
	}
	switch v.Field {
	case "previous_response_id":
		return RequestError("invalid_previous_response_id")
	case "queue_timeout":
		return RequestError("invalid_queue_timeout")
	case "":
		if v.Message == "invalid JSON body" {
			return RequestError("invalid_request_body")
		}
		return ValidationError("invalid_parameter", v.Message)
	default:
		return ValidationError("invalid_parameter", v.Field+": "+v.Message)
	}
}

func CostLevelError(field *CostLevelFieldError) *APIError {
	if field.Field == "auto_queue_position" {
		return ValidationError("invalid_cost_level", "Set auto_queue_position to a value between 0 and 100.")
	}
	return ValidationError("invalid_cost_level", field.Message)
}
