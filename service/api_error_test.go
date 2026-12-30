package service

import (
	"crynux_as/llmadapter"
	"errors"
	"testing"
)

func TestAPIErrorContracts(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{llmadapter.NewValidationError("queue_timeout", "zero"), "invalid_queue_timeout"},
		{llmadapter.NewValidationError("previous_response_id", "invalid"), "invalid_previous_response_id"},
		{llmadapter.NewValidationError("", "invalid JSON body"), "invalid_request_body"},
		{errors.New("private detail"), "internal_server_error"},
	} {
		got := AdapterError(tc.err)
		if *got != *RequestError(tc.code) || got.Message == "private detail" || got.Code != tc.code {
			t.Fatalf("adapter error: %+v", *got)
		}
	}
	detail := "private detail"
	for _, tc := range []struct {
		reason    uint8
		typ, code string
	}{
		{12, "timeout", "queue_timeout"}, {13, "timeout", "execution_timeout"}, {11, "invalid_request_error", "model_not_allowed"}, {0, "server_error", "task_failed"}, {3, "server_error", "incorrect_result"},
	} {
		got := JobAPIError(tc.reason, &detail)
		_, want := TaskFailure(tc.reason, nil)
		if got.Code != tc.code || got.Type != tc.typ || got.Message != want {
			t.Fatalf("failed response: %+v", *got)
		}
	}
	if got := RequestError("timeout"); got.Type != "timeout" || got.Message != "The request timed out." {
		t.Fatalf("request timeout: %+v", *got)
	}
}
