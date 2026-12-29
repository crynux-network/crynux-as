# Task Job Processing

This document is the authority for `task_jobs`, `task_call_records`, `usage_stats_pending_call_records`, `credit_events`, and `credit_accounts` ownership during task request processing, including Credits hold and ledger consistency rules. API field contracts remain in [llm-api.md](./llm-api.md). Credits formulas remain in [credits-billing.md](./credits-billing.md). Deposit ledger events remain in [deposit-processing.md](./deposit-processing.md). System structure remains in [architecture.md](./architecture.md).

## Table Responsibilities

### `task_jobs`

`task_jobs` MUST store execution state for an accepted task request while the job remains within the configured retention window.

Each row MUST contain:

* project and user ownership
* task type, API type, model, hardware selection, and canonical `TaskArgsJSON`
* Bridge client task ID when submitted
* execution status and billing status
* raw result JSON and formatted result JSON when available for LLM OpenAI-compatible jobs
* versioned `billing_data` with common `priority_gwei`, billed VRAM, and `task_fee_wei`; LLM token-settlement coefficients or the fixed Image or Video settlement Credits; optional audit field `locked_credits`
* `credits_locked` and `credits_lock_status` (`none`, `held`, or `released`) for the create-time Credits soft lock
* optional Responses public ID
* `task_call_record_id` after the terminal settle or failure record transaction commits
* `started_at` and `completed_at` when set

`task_jobs` MUST NOT be the permanent store of billed token counts. Final prompt, completion, and total token counts MUST live only on `task_call_records`. Unlock of a Credits hold MUST use `credits_lock_status` and `credits_locked`, not `billing_data.locked_credits`.

Image jobs MUST store successful PNG results only under `{llm.task_result_dir}/{task_jobs.id}/{index}.png`. The worker MUST download every expected image index from Bridge into that directory before the success settle transaction. Image jobs MUST NOT write PNG bytes or base64 image payloads into `raw_result_json`, `formatted_result_json`, or any other MySQL column. Video jobs MUST store the successful MP4 result only at `{llm.task_result_dir}/{task_jobs.id}/0.mp4`, downloaded from Bridge before the success settle transaction, and MUST NOT write MP4 bytes into any MySQL column. The result directory path MUST be derived from `task_jobs.id` and MUST NOT be stored as a database column.

Retention:

* Terminal jobs with status `completed` and billing status `billed`, or status `failed` and billing status `not_billed`, and with a non-null `task_call_record_id`, MUST be deleted when `completed_at` is older than `llm.job_retention_days`.
* Non-terminal jobs, terminal jobs without a call record, and jobs still pending billing MUST NOT be deleted.
* The retention cleanup worker MUST select a bounded batch of candidate IDs through the terminal cleanup index, delete only that batch of `task_jobs` rows in one transaction, then delete each corresponding `{llm.task_result_dir}/{id}` directory when present, and repeat until a batch deletes fewer than the batch size.
* Retention cleanup MUST NOT delete `task_call_records`, `credit_events`, or `credit_accounts` rows.

### `task_call_records`

`task_call_records` MUST permanently store one finished call for usage stats, Recent Requests finished rows, and Charges join targets.

Each row MUST contain:

* account `user_id` snapshot, project, task type, API type, model, and optional unique `task_job_id`
* final status (`success` or `failed`)
* loaded-model identity `model_cache_hash` (lowercase hex) and `dtype`, both derived locally from the final TaskArgs execution identity with the same hash rules as the loaded-models cache; they MUST be empty only when the TaskArgs carry no `dtype`, such as Provider tasks
* display fields `quantization_config` and `components` (LLM `components` is null)
* Image workload fields `image_width`, `image_height`, `image_steps`, and `image_count` (all zero for other task types)
* prompt, completion, and total token counts when token usage applies
* `token_usage_applicable`
* `priority_gwei`
* `accepted_at`, `completed_at`, and `duration_ms = completed_at - accepted_at`
* billed effective VRAM

Failed call records MUST store the same identity and workload fields when known. Historical rows created before these columns existed are not backfilled.

`task_call_records` MUST NOT store request bodies, prompts, completions, result bodies, pricing coefficients, task fee, queue median, estimated seconds, or the actual Credits amount charged.

`task_job_id` MUST remain as the source identifier and settle dedupe key. It is not a foreign key. After a job is deleted, the call record MUST keep `task_job_id` unchanged.

### `usage_stats_pending_call_records`

`usage_stats_pending_call_records` MUST store temporary queue rows for finished calls that have not yet entered base usage-stats aggregation.

Each row MUST contain only:

* `call_record_id`, equal to the permanent `task_call_records.id` and used as the primary key

Creating a `task_call_records` row MUST insert the matching pending row in the same database transaction. The pending row MUST NOT be written outside that transaction. The pending table MUST NOT store request bodies, result bodies, Credits amounts, or aggregation state beyond the call-record identity.

Retention cleanup of `task_jobs` MUST NOT delete pending rows. After base aggregation applies a bounded pending batch to the stats tables, the same aggregation transaction MUST delete those pending rows.

### `credit_events`

`credit_events` MUST permanently store every actual Credits balance change.

For task charging:

* A processed task charge event MUST reference the call record ID in `ref_id`.
* The event `amount` MUST be the actual Credits debit applied to the account.
* The `(type, ref_id)` pair MUST be unique so one call record produces at most one task charge event.

When settle computes a positive Credits amount, the service MUST charge `min(computed_credits, available)` where `available = max(balance - remaining_locked, 0)` after the current job hold is released. The debit MUST NOT consume Credits still locked by other jobs. When that amount is greater than zero, the event amount MUST equal the applied debit. When available is zero, the service MUST write the success call record and MUST NOT create a task charge event. When the charged amount is less than the computed amount, the platform MUST absorb the shortfall.

The destructive task-schema migration MUST reject any negative `credit_accounts.balance`, delete prior task, call-record, deposit, usage, and ledger history, and preserve users, projects, account balances, and blockchain cursors. It MUST create one processed opening-balance event for every positive account balance with amount equal to that balance and `ref_id` equal to the user ID. It MUST NOT create an opening event for a zero balance.

### `credit_accounts`

`credit_accounts.balance` MUST equal the sum of that user's processed `credit_events` amounts after every committed deposit or task charge transaction. New writes after this schema MUST make that equality verifiable from processed events alone.

`credit_accounts.locked` MUST be a non-negative Credits amount reserved by in-flight jobs. Pre-lock and unlock MUST change only `locked`. `balance` MUST change only through processed ledger events. Available Credits MUST be `balance - locked`. The account API MUST return `balance`, `locked`, and `available`.

A reconciler MUST periodically correct `credit_accounts.locked` to the sum of `task_jobs.credits_locked` where `credits_lock_status = held` for the same user. For each account, the reconciler MUST lock that account row with `SELECT ... FOR UPDATE`, compute the held-job sum in the same transaction after that lock, set `locked` to that sum when they differ, and MUST emit an error log.

## Request Processing Flow

```mermaid
flowchart TD
  A[Validate request] -->|invalid before job| R[Return error without call record]
  A -->|valid| B[Estimate task fee]
  B -->|estimate failure| R
  B -->|ok| C[Reserve available Credits and create task_jobs]
  C -->|insufficient available| R
  C -->|ok| D[Bridge submit and poll]
  D -->|success raw result| E[Format result]
  E --> G[Success settle transaction]
  D -->|terminal failure| H[Failure record transaction]
  G --> I[Usage stats aggregation]
  H --> I
  I --> J[Retention cleanup after job_retention_days]
```

### Failure before job creation

When authentication succeeds but request validation, VRAM resolution, task-fee estimation, or Credits reserve fails before an `task_jobs` row is created, the API MUST return the corresponding HTTP error and MUST NOT write a `task_call_records` row, MUST NOT write a `usage_stats_pending_call_records` row, MUST NOT create a job, MUST NOT create a Credits event, and MUST NOT change the account balance or `locked`.

### Job creation

When the request is accepted for execution, the API MUST reserve the estimated Credits and create one `task_jobs` row in the same database transaction: lock `credit_accounts` with `SELECT ... FOR UPDATE`, require `available >= estimate`, increase `locked` by `estimate`, and insert the job with status `pending_submit`, `credits_lock_status = held`, `credits_locked = estimate`, create-time snapshots for user, the resolved effective `priority_gwei`, VRAM, task-fee fields, and execution-time coefficients, and the fully expanded `TaskArgsJSON`. If any step fails, the transaction MUST roll back so no hold remains without a job.

After that create transaction commits for a Crynux Network job, AS MUST evaluate node model inventory from the full loaded-models cache as specified in [llm-api.md](./llm-api.md) and [raw-task-api.md](./raw-task-api.md). When the required model file set has no on-disk node coverage, the API MUST return HTTP 400 with `code` `model_not_ready` and MUST NOT wait for job completion. The persisted job, Credits hold, Bridge submit, settle, and failure paths MUST continue unchanged. Provider jobs MUST NOT use this gate.

For Responses requests with `previous_response_id`, the API MUST resolve the previous job before creating the new job:

* The previous job MUST belong to the same project.
* The previous job MUST be a Responses job with status `completed`.
* The previous job MUST still be inside `llm.job_retention_days` from `completed_at`.
* The API MUST build history from the previous job's `TaskArgsJSON` and `raw_result_json`, strip leading system messages that came from that previous call's instructions, append the previous assistant output, then append this request's instructions and input.
* The new job MUST store the fully expanded message list in `TaskArgsJSON` so later execution and later `previous_response_id` references do not require ancestor jobs to still exist.
* Missing, cross-project, expired, non-Responses, incomplete, or failed previous IDs MUST return an invalid-request error that does not reveal other projects' data.

### Bridge submit, status query, download, and format

The Task job worker MUST:

1. Submit `pending_submit` jobs to Bridge and store the Bridge client task ID.
2. Poll in-flight jobs and move them to `in_progress` when Bridge reports progress.
3. Download the raw result for a successful Bridge task.
4. Format the public API payload through `llmadapter/`.
5. Enter the success settle transaction or the failure record transaction exactly once.

A `pending_submit` job older than `llm.job_submit_timeout` seconds MUST be marked failed through the failure record transaction and MUST NOT be submitted to Bridge.

### Success settle transaction

The success settle transaction MUST lock the job row and, in one commit, write:

1. release of the Credits hold when `credits_lock_status` is `held`, then set `credits_lock_status` to `released`
2. one success `task_call_records` row with final tokens and the Credits recalculation snapshot, and one matching `usage_stats_pending_call_records` row
3. when `charge = min(computed_credits, available)` is greater than zero, where `available = max(balance - remaining_locked, 0)` after the current hold release, one processed LLM `credit_events` row and the matching `credit_accounts` debit of `charge`
4. the job terminal update to status `completed`, billing status `billed`, raw and formatted results, `completed_at`, and `task_call_record_id`

The transaction MUST NOT write final token counts onto the job row. The transaction MUST NOT write the charged Credits amount onto the call record. Unlock and terminal settle MUST NOT commit in separate transactions.

If the job already has `task_call_record_id`, or is already `completed` and `billed`, the settle path MUST leave existing rows unchanged and MUST NOT create another call record, Credits event, or second unlock debit.

### Failure record transaction

The failure record transaction MUST lock the job row and, in one commit, write:

1. release of the Credits hold when `credits_lock_status` is `held`, then set `credits_lock_status` to `released`
2. one failed `task_call_records` row and one matching `usage_stats_pending_call_records` row
3. the job terminal update to status `failed`, billing status `not_billed`, numeric `abort_reason` (zero when absent), original `error_message`, `completed_at`, and `task_call_record_id`

It MUST NOT create a Credits event and MUST NOT change the account balance.

If the job already has `task_call_record_id`, the failure path MUST leave existing rows unchanged and MUST NOT unlock again.

### Raw Task abort

Raw Task abort is specified in [raw-task-api.md](./raw-task-api.md). The worker MUST treat a job that is already terminal as finished and MUST NOT submit it to Bridge, poll Bridge status for settlement, download a result, or enter the success settle transaction for that job. When abort succeeds through the failure record transaction before Bridge submit, the worker MUST NOT create a Bridge task for that job.

Abort of a job that already has a Bridge client task ID MUST call Bridge abort and MUST run the failure record transaction only after Bridge abort succeeds. AS MUST NOT mark the job failed or unlock Credits while Bridge still reports the ClientTask as running.

Worker phase and status updates for Bridge in-flight jobs MUST update only rows whose status is still `submitted` or `in_progress`. Startup reset of incomplete jobs MUST update only rows whose status is still `submitted` or `in_progress` and whose `task_call_record_id` is null. A concurrent abort that has already committed the failure record transaction MUST leave the terminal job unchanged.

### Responses lookup

`GET /responses/:id` MUST return the job's pending, completed, or failed Responses object while the job remains readable for the same project.

When a completed Responses job's `completed_at` is older than `llm.job_retention_days`, or the job has already been deleted by retention cleanup, `GET /responses/:id` MUST return HTTP 404.

### Recent Requests

`GET /v1/projects/:project_id/requests` MUST return one merged list of:

* unfinished jobs for the project with statuses mapped to `queued` or `in_progress`
* finished call records for the project with statuses mapped to `success` or `failed`

The handler MUST run one MySQL statement that:

1. selects at most `llm.project_recent_requests_limit` unfinished jobs through the project/status/created index
2. selects at most `llm.project_recent_requests_limit` call records through the project/created index
3. left-joins processed task charge events only to that bounded call-record candidate set
4. left-joins `task_jobs` to that bounded call-record candidate set on `task_call_records.task_job_id = task_jobs.id` so a retained job can supply `abort_reason` and `error_message` for failed finished rows
5. unions the two candidate sets and applies the final limit with deterministic descending order by accepted/created time, source, and id

In-progress items MUST return null for tokens, duration, and credits. Finished items MUST return credits from the processed event amount, or `0` when no event exists. Finished items MUST return null for `prompt_tokens`, `completion_tokens`, and `total_tokens` when `token_usage_applicable` is unset or the call is an Image or Video task. Image and Video call records MUST store `token_usage_applicable = 0` for both success and failure.

Each item MUST include `task_type` (`llm`, `image`, or `video`), optional display `quantization_config` / `components`, Image workload fields `image_width`, `image_height`, `image_steps`, and `image_count` (null for other task types or when unknown), and Video workload fields `video_width`, `video_height`, `video_num_frames`, `video_steps`, and `video_count` (null for other task types or when unknown). Unfinished `job` rows MUST derive the same fields from `task_jobs.task_type` and `task_args_json`, with loaded-models lookup when available.

Each item MUST include `phase` and nullable `error_message`. Only failed calls with a retained job include `error_code`.

* For `source = job`, `phase` MUST be `task_jobs.phase` (or `queued` when empty). `error_message` MUST be null.
* For `source = call_record` with status `success`, `phase` MUST be `success` and `error_message` MUST be null.
* For `source = call_record` with status `failed`, `phase` MUST be `failed`. When a job is retained, AS MUST format `error_code` and `error_message` using the [Raw Task API](./raw-task-api.md#task-creation) mapping. Otherwise `error_message` MUST be null.

`task_call_records` MUST NOT store `error_message`. Failure diagnostics remain on `task_jobs` for the job retention window only.

Each item MUST include `source` (`job` or `call_record`) and numeric `id`. Clients MUST treat `(source, id)` as the stable row key.

### Charges

`GET /v1/account/charges` MUST select processed task charge events for the authenticated user through the user/type/status/id index, compute total from that event set, then in one SQL statement join only the selected page of event `ref_id` values to `task_call_records` and those call records to `projects`. The response `credits` field MUST equal the event amount. The response MUST include `project_name` from the current project row. Charge items MUST include the same `task_type`, display identity, Image workload fields, and Video workload fields as Recent Requests finished rows.

### Usage stats

The base usage-stats worker MUST consume `usage_stats_pending_call_records` in bounded batches ordered by `call_record_id` ascending. Each batch MUST:

1. lock the singleton `usage_stats_progress` row with `project_id = 0` using `SELECT ... FOR UPDATE`
2. select at most a fixed batch of pending `call_record_id` values before joining other tables
3. load only that bounded candidate set from `task_call_records` and matching processed task-charge `credit_events`
4. update account hourly, project hourly, project-model 10-minute, and project-duration 10-minute stats by `accepted_at`
5. set `projects.last_request_at` to the greater of its current value and each aggregated record's `accepted_at` Unix second
6. mark affected projects dirty for snapshot refresh
7. delete the processed pending rows in the same transaction

The worker MUST NOT select unfinished aggregation work by scanning `task_call_records` with an advancing ID cursor. When a pending ID has no permanent call-record row, the batch MUST fail and MUST leave the pending rows unchanged.

Usage stats workers MUST read token counts, Image `image_count`, Video `video_count`, loaded-model identity fields, and success/failure status from `task_call_records`, and MUST read charged Credits only from processed LLM `credit_events` referenced by call record ID.

Account and project hourly aggregates MUST accumulate `image_count` only from Image task call records and `video_count` only from Video task call records; other task types MUST add zero to each counter. `GET /v1/account/stats` MUST return the summed `image_count` and `video_count` for the selected range. `GET /v1/projects/:project_id/stats` MUST include `image_count` and `video_count` on each `token_series` point.

Project model 10-minute aggregates MUST key rows by the unique index `(project_id, model_cache_hash, dtype, model, period_start)`, and Top-10 snapshots MUST group by `(model_cache_hash, dtype, model)`. Empty `model_cache_hash` or `dtype` MUST participate in the key as empty strings; rows with different hashes MUST NOT merge. Aggregates MUST store redundant `task_type`, `quantization_config`, and `components` for API and UI. Image rows MUST accumulate `image_count` and Video rows MUST accumulate `video_count`; other task types MUST keep each counter at zero. `GET /v1/projects/:project_id/stats/models` MUST return `rank`, `model`, `model_cache_hash`, `dtype`, `task_type`, `quantization_config`, `components`, `request_count`, `prompt_tokens`, `completion_tokens`, `image_count`, `video_count`, `success_rate`, and `credits` for each row.

## Status Mapping

| Job status | Recent Requests status | Responses status |
|------------|------------------------|------------------|
| `pending_submit` | `queued` | `queued` |
| `submitted` | `in_progress` | `in_progress` |
| `in_progress` | `in_progress` | `in_progress` |
| `completed` | represented by call record `success` | `completed` |
| `failed` | represented by call record `failed` | `failed` |

Finished Recent Requests rows MUST come from `task_call_records`, not from terminal `task_jobs` rows.

## Idempotency Rules

Any retry, duplicate worker tick, or repeated settle/failure call MUST satisfy all of the following:

* at most one `task_call_records` row per `task_job_id`
* at most one task charge `credit_events` row per call record ID
* at most one balance debit for that charge
* job `task_call_record_id` set only after the matching call record exists in the same transaction
