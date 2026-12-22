package service

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"crynux_as/bridge"
	"crynux_as/config"
	"crynux_as/models"
)

func TestAdvanceTaskJobsPagesPastRunningJobs(t *testing.T) {
	db := setupUsageStatsTestDB(t)
	now := time.Now()
	pending := models.TaskJob{
		CreatedAt: now, ExecutionSource: models.ExecutionSourceCrynux,
		TaskType: models.TaskTypeImage, TaskArgsJSON: "{}",
		BillingData: `{"version":1,"priority_gwei":"1","billed_vram":32,"task_fee_wei":"1","image":{}}`,
	}
	var jobs []models.TaskJob
	for id := uint(1); id <= taskJobBatchLimit; id++ {
		job := pending
		job.CreatedAt = now.Add(-time.Minute)
		job.BridgeClientTaskID = &id
		job.Status = models.TaskJobStatusInProgress
		jobs = append(jobs, job)
	}
	provider, finished := pending, pending
	provider.ExecutionSource = models.ExecutionSourceOpenAI
	finished.Status = models.TaskJobStatusCompleted
	jobs = append(jobs, provider, finished)
	for range 51 {
		jobs = append(jobs, pending)
	}
	if err := db.CreateInBatches(&jobs, 20).Error; err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/inference_tasks/batch/status":
			var req bridge.BatchGetRawTaskStatusRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.ClientTaskIDs) != taskJobBatchLimit {
				t.Errorf("unexpected status batch: %v, %v", req, err)
			}
			// A terminal transition must not shift the next page. New jobs wait until the next tick.
			if err := db.Model(&models.TaskJob{}).Where("id = ?", jobs[0].ID).Update("status", models.TaskJobStatusFailed).Error; err != nil {
				t.Error(err)
			}
			late := pending
			if err := db.Create(&late).Error; err != nil {
				t.Error(err)
			}
			var results []bridge.BatchGetRawTaskStatusItemResult
			for _, id := range req.ClientTaskIDs {
				results = append(results, bridge.BatchGetRawTaskStatusItemResult{
					ClientTaskID: id, ClientTask: &bridge.RawClientTask{Status: "running", Phase: "running"},
				})
			}
			if err := json.NewEncoder(w).Encode(map[string]any{"data": results}); err != nil {
				t.Error(err)
			}
		case "/v1/inference_tasks/batch":
			var req bridge.BatchCreateRawTaskRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Tasks) != 51 {
				t.Errorf("unexpected create batch size %d: %v", len(req.Tasks), err)
			}
			var results []bridge.BatchCreateRawTaskItemResult
			for i := range req.Tasks {
				results = append(results, bridge.BatchCreateRawTaskItemResult{
					Index: i, ClientTask: &bridge.RawClientTask{ID: uint(1000 + i)},
				})
			}
			if err := json.NewEncoder(w).Encode(map[string]any{"data": results}); err != nil {
				t.Error(err)
			}
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cfg := &config.AppConfig{}
	cfg.Bridge.BaseURL = server.URL
	cfg.LLM.JobSubmitTimeout = 600
	config.SetConfigForTest(cfg)
	t.Cleanup(func() { config.SetConfigForTest(nil) })
	if err := advanceTaskJobs(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var submitted int64
	if err := db.Model(&models.TaskJob{}).Where("status = ? AND bridge_client_task_id IS NOT NULL", models.TaskJobStatusSubmitted).Count(&submitted).Error; err != nil {
		t.Fatal(err)
	}
	if submitted != 51 {
		t.Fatalf("submitted %d jobs, want 51", submitted)
	}
}

func TestTaskJobTaskFeeWei(t *testing.T) {
	job := &models.TaskJob{
		TaskFeeGwei: &models.BigInt{Int: *big.NewInt(321)},
	}
	got, err := taskJobTaskFeeWei(job)
	if err != nil {
		t.Fatal(err)
	}
	if got.Cmp(big.NewInt(321_000_000_000)) != 0 {
		t.Fatalf("task fee = %s, want 321000000000", got)
	}
}

func TestTaskJobTaskFeeWeiSupportsFeeAboveUint64(t *testing.T) {
	taskFeeGwei, ok := new(big.Int).SetString("20000000000", 10)
	if !ok {
		t.Fatal("parse task fee")
	}
	job := &models.TaskJob{
		TaskFeeGwei: &models.BigInt{Int: *taskFeeGwei},
	}
	got, err := taskJobTaskFeeWei(job)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "20000000000000000000" {
		t.Fatalf("task fee = %s, want 20000000000000000000", got)
	}
}

func TestTaskJobTaskFeeWeiRejectsMissingAndNegative(t *testing.T) {
	if _, err := taskJobTaskFeeWei(&models.TaskJob{}); err == nil {
		t.Fatal("missing task fee was accepted")
	}

	job := &models.TaskJob{
		TaskFeeGwei: &models.BigInt{Int: *big.NewInt(-1)},
	}
	if _, err := taskJobTaskFeeWei(job); err == nil {
		t.Fatal("negative task fee was accepted")
	}
}

func TestIsTaskJobSubmitTimedOut(t *testing.T) {
	now := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)
	timeout := 10 * time.Minute

	if isTaskJobSubmitTimedOut(&models.TaskJob{CreatedAt: now.Add(-9 * time.Minute)}, timeout, now) {
		t.Fatal("job younger than timeout was treated as timed out")
	}
	if !isTaskJobSubmitTimedOut(&models.TaskJob{CreatedAt: now.Add(-10 * time.Minute)}, timeout, now) {
		t.Fatal("job at timeout was not treated as timed out")
	}
	if !isTaskJobSubmitTimedOut(&models.TaskJob{CreatedAt: now.Add(-11 * time.Minute)}, timeout, now) {
		t.Fatal("job older than timeout was not treated as timed out")
	}
}
