package service

const (
	abortErrorReported    = 6
	abortCreatorCancelled = 7
)

type taskFailure struct {
	code    string
	message string
}

// Keys are Relay TaskAbortReason values. The terminal reason takes precedence
// over any earlier node report from the same inference task.
var abortFailures = map[uint8]taskFailure{
	1:                     {"timeout", "The task timed out."},
	2:                     {"model_download_failed", "The node could not download the model."},
	3:                     {"incorrect_result", "The task result failed verification."},
	4:                     {"task_fee_too_low", "The task fee was too low."},
	5:                     {"group_timeout", "Too few results arrived before the verification deadline."},
	abortErrorReported:    {"task_args_invalid", "The node rejected the task parameters. Check the parameters supported by the selected model."},
	abortCreatorCancelled: {"creator_cancelled", "The task was cancelled by its creator."},
	8:                     {"creator_validation_timeout", "The task creator did not finish validation before the deadline."},
	9:                     {"result_upload_timeout", "The node did not finish uploading the result before the deadline."},
	10:                    {"node_slashed", "The assigned node was penalized and the task was stopped."},
	11:                    {"model_not_allowed", "The selected model is not allowed on the network."},
	12:                    {"queue_timeout", "No node was assigned before the queue timeout."},
	13:                    {"execution_timeout", "The node did not finish the task before the execution deadline."},
}

// TaskFailure formats a failed job without changing its stored report.
func TaskFailure(reason uint8, report *string) (code, message string) {
	var detail string
	if report != nil {
		detail = *report
	}
	if failure, ok := abortFailures[reason]; ok {
		if detail == "" || reason == abortCreatorCancelled && detail == RawTaskAbortErrorMessage {
			return failure.code, failure.message
		}
		if reason == abortErrorReported {
			return failure.code, detail
		}
		return failure.code, failure.message + " Node report: " + detail
	}
	if detail == "" {
		detail = "The task failed without a specific explanation."
	}
	return "task_failed", detail
}
