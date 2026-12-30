package service

import (
	"strings"
	"testing"
)

func TestTaskFailure(t *testing.T) {
	for reason, want := range []string{"task_failed", "task_failed", "task_failed", "incorrect_result", "task_failed", "group_timeout", "task_args_invalid", "creator_cancelled", "creator_validation_timeout", "result_upload_timeout", "node_slashed", "model_not_allowed", "queue_timeout", "execution_timeout"} {
		code, msg := TaskFailure(uint8(reason), nil)
		if code != want || msg == "" || msg == code {
			t.Errorf("reason %d: %q %q", reason, code, msg)
		}
	}
	report := "The selected model does not support negative_prompt."
	if code, msg := TaskFailure(6, &report); code != "task_args_invalid" || msg != "Invalid task parameters: "+report {
		t.Fatal(code, msg)
	}
	if code, msg := TaskFailure(3, &report); code != "incorrect_result" || msg != taskFailureMessage || strings.Contains(msg, report) {
		t.Fatal(code, msg)
	}
	if code, msg := TaskFailure(255, nil); code != "task_failed" || msg == "" {
		t.Fatal(code, msg)
	}
}

func TestJobAPIError(t *testing.T) {
	report := "internal diagnostics"
	for _, reason := range []uint8{0, 3, 5, 8, 9, 10, 255} {
		e := JobAPIError(reason, &report)
		if e.Message != taskFailureMessage || e.Type != "server_error" || e.Code == "" {
			t.Errorf("reason %d: %+v", reason, e)
		}
	}
	for _, reason := range []uint8{12, 13} {
		e := JobAPIError(reason, &report)
		if e.Type != "timeout" || e.Code == "timeout" || strings.Contains(e.Message, report) {
			t.Fatal(e)
		}
	}
	if e := JobAPIError(6, nil); e.Type != "invalid_request_error" || e.Message != invalidTaskMessage {
		t.Fatal(e)
	}
	if e := JobAPIError(13, nil); e.Message != "Your task took too long to complete." {
		t.Fatal(e)
	}
}

func TestRequestFeeErrors(t *testing.T) {
	for cause, want := range map[error]string{ErrTaskFeeBelowMinimum: "cost_level_too_low", ErrAutoMaxCreditsInsufficient: "max_credits_too_low", ErrMaxCreditsExceeded: "max_credits_exceeded", ErrInsufficientBalance: "insufficient_credits"} {
		e := FeeError(cause)
		if e.Code != want || e.Type == "" || e.Message == "" {
			t.Fatal(e)
		}
	}
}
