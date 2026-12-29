package service

import (
	"strings"
	"testing"
)

func TestTaskFailure(t *testing.T) {
	for reason, want := range []string{"task_failed", "timeout", "model_download_failed", "incorrect_result", "task_fee_too_low", "group_timeout", "task_args_invalid", "creator_cancelled", "creator_validation_timeout", "result_upload_timeout", "node_slashed", "model_not_allowed", "queue_timeout", "execution_timeout"} {
		code, msg := TaskFailure(uint8(reason), nil)
		if code != want || msg == "" || msg == code {
			t.Errorf("reason %d: %q %q", reason, code, msg)
		}
	}
	report := "The selected model does not support negative_prompt."
	if code, msg := TaskFailure(6, &report); code != "task_args_invalid" || msg != report {
		t.Fatal(code, msg)
	}
	if code, msg := TaskFailure(3, &report); code != "incorrect_result" || !strings.Contains(msg, "verification") || !strings.Contains(msg, report) {
		t.Fatal(code, msg)
	}
	if code, msg := TaskFailure(255, nil); code != "task_failed" || msg == "" {
		t.Fatal(code, msg)
	}
}
