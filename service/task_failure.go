package service

import "strings"

const (
	abortCreatorCancelled = 7
	taskFailureMessage    = "Something went wrong on our end. Please try again. If the issue persists, contact support with your task ID."
	invalidTaskMessage    = "Invalid task parameters. Check that your settings are supported by the selected model and try again."
)

var abortFailures = map[uint8]string{
	3:                     "incorrect_result",
	5:                     "group_timeout",
	6:                     "task_args_invalid",
	abortCreatorCancelled: "creator_cancelled",
	8:                     "creator_validation_timeout",
	9:                     "result_upload_timeout",
	10:                    "node_slashed",
	11:                    "model_not_allowed",
	12:                    "queue_timeout",
	13:                    "execution_timeout",
}

func invalidTaskMessageFor(detail string) string {
	detail = strings.TrimSpace(detail)
	if detail == "" {
		return invalidTaskMessage
	}
	return "Invalid task parameters: " + detail
}

// Only parameter errors include the original report. Other failures can contain internal diagnostics.
func TaskFailure(reason uint8, report *string) (code, message string) {
	code = abortFailures[reason]
	switch code {
	case "":
		return "task_failed", taskFailureMessage
	case "task_args_invalid":
		if report != nil {
			return code, invalidTaskMessageFor(*report)
		}
		return code, invalidTaskMessage
	case "queue_timeout":
		return code, "Your task remained in the queue longer than the configured queue timeout. Increase `queue_timeout` to allow more waiting time, or raise your Cost Level for higher priority, then try again."
	case "execution_timeout":
		return code, "Your task took too long to complete."
	case "model_not_allowed":
		return code, "This model is unavailable on Crynux AS. Please choose another model."
	case "creator_cancelled":
		return code, "This task was cancelled."
	default:
		return code, taskFailureMessage
	}
}
