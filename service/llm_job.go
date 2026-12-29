package service

import (
	"context"
	"crynux_as/bridge"
	"crynux_as/config"
	"crynux_as/models"
	"crynux_as/utils"
	"errors"
	"fmt"
	"math/big"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrTaskJobNotFound    = errors.New("task job not found")
	ErrTaskJobWaitTimeout = errors.New("task job wait timeout")
)

type CreateTaskJobInput struct {
	Project               *models.Project
	APIType               models.TaskAPIType
	Model                 string
	BilledVram            uint64
	Background            bool
	Stream                bool
	RequestBody           []byte
	TaskArgsJSON          string
	PriorityGwei          *big.Int
	TaskFeeGwei           *big.Int
	MedianPriorityGwei    *big.Int
	EstimatedNodeSeconds  *float64
	VramWeight            *float64
	ConstantSeconds       *float64
	SecondsPerInputToken  *float64
	SecondsPerOutputToken *float64
	CreditsToLock         *big.Int
	QueueTimeout          *uint64
}

// ReserveCreditsAndCreateTaskJob locks estimated Credits on the account and creates
// the task job in one transaction. available = balance - locked must cover CreditsToLock.
func ReserveCreditsAndCreateTaskJob(ctx context.Context, db *gorm.DB, in CreateTaskJobInput) (*models.TaskJob, error) {
	if in.Project == nil {
		return nil, errors.New("project is required")
	}
	if in.Model == "" {
		return nil, errors.New("model is required")
	}
	if in.TaskArgsJSON == "" {
		return nil, errors.New("task args json is required")
	}
	taskArgsJSON, err := EnsureTaskSeed(in.TaskArgsJSON, models.TaskTypeLLM)
	if err != nil {
		return nil, err
	}
	if in.PriorityGwei == nil || in.PriorityGwei.Sign() <= 0 {
		return nil, errors.New("priority_gwei is required")
	}
	if in.TaskFeeGwei == nil || in.TaskFeeGwei.Sign() < 0 {
		return nil, errors.New("task_fee_gwei is required")
	}
	if in.VramWeight == nil || in.ConstantSeconds == nil || in.SecondsPerInputToken == nil || in.SecondsPerOutputToken == nil {
		return nil, errors.New("llm billing data is required")
	}
	if in.CreditsToLock == nil || in.CreditsToLock.Sign() <= 0 {
		return nil, errors.New("credits_to_lock must be positive")
	}
	if err := ValidateOptionalQueueTimeout(in.QueueTimeout); err != nil {
		return nil, err
	}
	taskFeeWei := new(big.Int).Mul(in.TaskFeeGwei, big.NewInt(1_000_000_000))
	billingData, err := models.EncodeTaskBillingData(models.TaskBillingData{
		Version:       models.TaskBillingDataVersion,
		PriorityGwei:  in.PriorityGwei.String(),
		BilledVram:    in.BilledVram,
		TaskFeeWei:    taskFeeWei.String(),
		LockedCredits: in.CreditsToLock.String(),
		LLM: &models.LLMTaskBillingData{
			VramWeight:            *in.VramWeight,
			ConstantSeconds:       *in.ConstantSeconds,
			SecondsPerInputToken:  *in.SecondsPerInputToken,
			SecondsPerOutputToken: *in.SecondsPerOutputToken,
			CreditsPerGwei:        config.GetConfig().LLM.CreditsPerGwei,
		},
	})
	if err != nil {
		return nil, err
	}
	job := models.TaskJob{
		ProjectID:         in.Project.ID,
		UserID:            in.Project.UserID,
		PriorityGwei:      models.BigInt{Int: *new(big.Int).Set(in.PriorityGwei)},
		SortablePriority:  models.FormatSortablePriority(in.PriorityGwei),
		ExecutionSource:   models.ExecutionSourceCrynux,
		TaskType:          models.TaskTypeLLM,
		APIType:           in.APIType,
		Model:             in.Model,
		BilledVram:        in.BilledVram,
		MinVram:           &in.BilledVram,
		Background:        in.Background,
		Stream:            in.Stream,
		RequestBody:       in.RequestBody,
		TaskArgsJSON:      taskArgsJSON,
		Status:            models.TaskJobStatusPendingSubmit,
		Phase:             "queued",
		BillingData:       billingData,
		CreditsLocked:     models.BigInt{Int: *new(big.Int).Set(in.CreditsToLock)},
		CreditsLockStatus: models.TaskJobCreditsLockHeld,
	}
	if in.QueueTimeout != nil {
		job.QueueTimeout = *in.QueueTimeout
	}
	if in.TaskFeeGwei != nil {
		job.TaskFeeGwei = &models.BigInt{Int: *new(big.Int).Set(in.TaskFeeGwei)}
	}
	if in.MedianPriorityGwei != nil {
		job.MedianPriorityGwei = &models.BigInt{Int: *new(big.Int).Set(in.MedianPriorityGwei)}
	}
	job.EstimatedNodeSeconds = cloneFloat64Ptr(in.EstimatedNodeSeconds)
	job.VramWeight = cloneFloat64Ptr(in.VramWeight)
	job.ConstantSeconds = cloneFloat64Ptr(in.ConstantSeconds)
	job.SecondsPerInputToken = cloneFloat64Ptr(in.SecondsPerInputToken)
	job.SecondsPerOutputToken = cloneFloat64Ptr(in.SecondsPerOutputToken)

	if in.APIType == models.TaskAPITypeResponses {
		token, err := utils.GenerateRandomToken(16)
		if err != nil {
			return nil, fmt.Errorf("generate response public id: %w", err)
		}
		job.PublicID = "resp_" + token
	}

	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	err = db.WithContext(dbCtx).Transaction(func(tx *gorm.DB) error {
		if err := reserveCreditsTx(tx, in.Project.UserID, in.CreditsToLock); err != nil {
			return err
		}
		return tx.Create(&job).Error
	})
	if err != nil {
		return nil, err
	}
	return &job, nil
}

func GetTaskJobByPublicID(ctx context.Context, db *gorm.DB, projectID uint, publicID string) (*models.TaskJob, error) {
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var job models.TaskJob
	err := db.WithContext(dbCtx).
		Where("project_id = ? AND public_id = ?", projectID, publicID).
		First(&job).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTaskJobNotFound
		}
		return nil, err
	}
	return &job, nil
}

func GetTaskJobByID(ctx context.Context, db *gorm.DB, jobID uint) (*models.TaskJob, error) {
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var job models.TaskJob
	err := db.WithContext(dbCtx).First(&job, jobID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTaskJobNotFound
		}
		return nil, err
	}
	return &job, nil
}

func WaitForTaskJob(ctx context.Context, db *gorm.DB, jobID uint, timeout time.Duration) (*models.TaskJob, error) {
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		job, err := GetTaskJobByID(ctx, db, jobID)
		if err != nil {
			return nil, err
		}
		if job.IsTerminal() {
			return job, nil
		}
		if time.Now().After(deadline) {
			return job, ErrTaskJobWaitTimeout
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func fillJobUserAndPriority(ctx context.Context, db *gorm.DB, job *models.TaskJob) error {
	if job.UserID != 0 && job.PriorityGwei.Sign() != 0 {
		return nil
	}
	project, err := loadProjectByID(ctx, db, job.ProjectID)
	if err != nil {
		return err
	}
	if job.UserID == 0 {
		job.UserID = project.UserID
	}
	if job.PriorityGwei.Sign() == 0 {
		effective, err := ResolveEffectivePriorityGwei(project)
		if err != nil {
			return err
		}
		job.PriorityGwei = models.BigInt{Int: *effective}
	}
	return nil
}

func CompleteAndSettleTaskJob(
	ctx context.Context,
	db *gorm.DB,
	job *models.TaskJob,
	rawResultJSON string,
	formattedResultJSON string,
	promptTokens, completionTokens, totalTokens uint64,
) (*models.TaskJob, error) {
	if job == nil {
		return nil, errors.New("job is required")
	}
	if job.Status == models.TaskJobStatusCompleted && job.BillingStatus == models.TaskJobBillingBilled {
		return job, nil
	}
	if err := fillJobUserAndPriority(ctx, db, job); err != nil {
		return nil, err
	}
	if job.UserID == 0 {
		return nil, errors.New("job user_id is required")
	}
	billing, err := job.DecodeBillingData()
	if err != nil {
		return nil, fmt.Errorf("decode billing data: %w", err)
	}
	if billing.LLM == nil {
		return nil, errors.New("job llm billing data is required")
	}
	priorityGwei, _ := new(big.Int).SetString(billing.PriorityGwei, 10)
	credits, err := CalcCredits(
		promptTokens,
		completionTokens,
		priorityGwei,
		billing.LLM.VramWeight,
		billing.LLM.ConstantSeconds,
		billing.LLM.SecondsPerInputToken,
		billing.LLM.SecondsPerOutputToken,
		billing.LLM.CreditsPerGwei,
	)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	dbCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	err = db.WithContext(dbCtx).Transaction(func(tx *gorm.DB) error {
		var locked models.TaskJob
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&locked, job.ID).Error; err != nil {
			return err
		}
		if locked.TaskCallRecordID != nil {
			*job = locked
			return nil
		}
		if locked.Status == models.TaskJobStatusCompleted && locked.BillingStatus == models.TaskJobBillingBilled {
			*job = locked
			return nil
		}

		if err := releaseCreditsHoldTx(tx, &locked); err != nil {
			return err
		}

		lockedBilling, err := locked.DecodeBillingData()
		if err != nil {
			return err
		}
		lockedPriority, _ := new(big.Int).SetString(lockedBilling.PriorityGwei, 10)
		jobID := locked.ID
		userID := locked.UserID
		if userID == 0 {
			userID = job.UserID
		}
		in := RecordTaskCallInput{
			UserID:               userID,
			ProjectID:            locked.ProjectID,
			TaskJobID:            &jobID,
			TaskType:             locked.TaskType,
			APIType:              locked.APIType,
			Model:                locked.Model,
			TaskArgsJSON:         locked.TaskArgsJSON,
			PromptTokens:         promptTokens,
			CompletionTokens:     completionTokens,
			TotalTokens:          totalTokens,
			PriorityGwei:         lockedPriority,
			TokenUsageApplicable: true,
			Status:               models.TaskCallStatusSuccess,
			Credits:              credits,
			AcceptedAt:           locked.CreatedAt,
			CompletedAt:          now,
			BilledVram:           lockedBilling.BilledVram,
			Charge:               true,
		}

		recordID, err := processTaskCallTx(tx, in)
		if err != nil {
			return err
		}

		updates := map[string]interface{}{
			"status":                  models.TaskJobStatusCompleted,
			"phase":                   "success",
			"estimated_completion_at": nil,
			"raw_result_json":         rawResultJSON,
			"formatted_result_json":   formattedResultJSON,
			"completed_at":            now,
			"billing_status":          models.TaskJobBillingBilled,
			"task_call_record_id":     recordID,
			"credits_lock_status":     locked.CreditsLockStatus,
		}
		if err := tx.Model(&models.TaskJob{}).Where("id = ?", locked.ID).Updates(updates).Error; err != nil {
			return err
		}
		return tx.First(job, locked.ID).Error
	})
	if err != nil {
		return nil, err
	}
	return job, nil
}

func FailAndRecordTaskJob(ctx context.Context, db *gorm.DB, job *models.TaskJob, errorMessage string) (*models.TaskJob, error) {
	return failAndRecordTaskJob(ctx, db, job, 0, errorMessage)
}

func failAndRecordTaskJob(ctx context.Context, db *gorm.DB, job *models.TaskJob, abortReason uint8, errorMessage string) (*models.TaskJob, error) {
	if job == nil {
		return nil, errors.New("job is required")
	}
	if err := fillJobUserAndPriority(ctx, db, job); err != nil {
		return nil, err
	}
	if job.UserID == 0 {
		return nil, errors.New("job user_id is required")
	}

	now := time.Now()
	dbCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	err := db.WithContext(dbCtx).Transaction(func(tx *gorm.DB) error {
		var locked models.TaskJob
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&locked, job.ID).Error; err != nil {
			return err
		}
		if locked.TaskCallRecordID != nil {
			*job = locked
			return nil
		}

		if err := releaseCreditsHoldTx(tx, &locked); err != nil {
			return err
		}

		lockedBilling, err := locked.DecodeBillingData()
		if err != nil {
			return err
		}
		lockedPriority, _ := new(big.Int).SetString(lockedBilling.PriorityGwei, 10)
		jobID := locked.ID
		userID := locked.UserID
		if userID == 0 {
			userID = job.UserID
		}
		in := RecordTaskCallInput{
			UserID:               userID,
			ProjectID:            locked.ProjectID,
			TaskJobID:            &jobID,
			TaskType:             locked.TaskType,
			APIType:              locked.APIType,
			Model:                locked.Model,
			TaskArgsJSON:         locked.TaskArgsJSON,
			PriorityGwei:         lockedPriority,
			TokenUsageApplicable: locked.TaskType == models.TaskTypeLLM,
			Status:               models.TaskCallStatusFailed,
			Credits:              big.NewInt(0),
			AcceptedAt:           locked.CreatedAt,
			CompletedAt:          now,
			BilledVram:           lockedBilling.BilledVram,
			Charge:               false,
		}

		recordID, err := processTaskCallTx(tx, in)
		if err != nil {
			return err
		}

		updates := map[string]interface{}{
			"status":                  models.TaskJobStatusFailed,
			"phase":                   "failed",
			"estimated_completion_at": nil,
			"abort_reason":            abortReason,
			"error_message":           errorMessage,
			"billing_status":          models.TaskJobBillingNotBilled,
			"completed_at":            now,
			"task_call_record_id":     recordID,
			"credits_lock_status":     locked.CreditsLockStatus,
		}
		if err := tx.Model(&models.TaskJob{}).Where("id = ?", locked.ID).Updates(updates).Error; err != nil {
			return err
		}
		return tx.First(job, locked.ID).Error
	})
	if err != nil {
		return nil, err
	}
	return job, nil
}

// FailTaskJob marks a job failed without writing a call record.
// Prefer FailAndRecordTaskJob for terminal failures that must enter usage stats.
func FailTaskJob(ctx context.Context, db *gorm.DB, jobID uint, errorMessage string) (*models.TaskJob, error) {
	now := time.Now()
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	err := db.WithContext(dbCtx).Transaction(func(tx *gorm.DB) error {
		var locked models.TaskJob
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&locked, jobID).Error; err != nil {
			return err
		}
		if locked.IsTerminal() {
			return nil
		}
		if err := releaseCreditsHoldTx(tx, &locked); err != nil {
			return err
		}
		return tx.Model(&models.TaskJob{}).Where("id = ?", jobID).Updates(map[string]interface{}{
			"status":                  models.TaskJobStatusFailed,
			"phase":                   "failed",
			"estimated_completion_at": nil,
			"error_message":           errorMessage,
			"billing_status":          models.TaskJobBillingNotBilled,
			"completed_at":            now,
			"credits_lock_status":     locked.CreditsLockStatus,
		}).Error
	})
	if err != nil {
		return nil, err
	}
	return GetTaskJobByID(ctx, db, jobID)
}

func taskJobUpperID(ctx context.Context, db *gorm.DB) (uint, error) {
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var id uint
	err := db.WithContext(dbCtx).Model(&models.TaskJob{}).Select("COALESCE(MAX(id), 0)").Scan(&id).Error
	return id, err
}

func listUnfinishedTaskJobs(ctx context.Context, db *gorm.DB, afterID, upperID uint) ([]models.TaskJob, error) {
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var jobs []models.TaskJob
	err := db.WithContext(dbCtx).
		Where("execution_source = ? AND status IN ?", models.ExecutionSourceCrynux, nonTerminalTaskJobStatuses()).
		Where("id > ? AND id <= ?", afterID, upperID).
		Order("id ASC").
		Limit(taskJobBatchLimit).
		Find(&jobs).Error
	if err != nil {
		return nil, err
	}
	return jobs, nil
}

func UpdateTaskJobBridgeTask(ctx context.Context, db *gorm.DB, jobID uint, bridgeClientTaskID uint) error {
	now := time.Now()
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	result := db.WithContext(dbCtx).Model(&models.TaskJob{}).
		Where("id = ? AND status = ?", jobID, models.TaskJobStatusPendingSubmit).
		Updates(map[string]interface{}{
			"bridge_client_task_id": bridgeClientTaskID,
			"status":                models.TaskJobStatusSubmitted,
			"phase":                 "queued",
			"started_at":            now,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}
	cfg := config.GetConfig()
	client := bridge.NewRawTaskClient(cfg.Bridge.BaseURL, cfg.Bridge.APIKey)
	if _, abortErr := client.AbortTask(ctx, bridgeClientTaskID); abortErr != nil {
		log.Errorf("abort orphan bridge task %d after job %d left pending_submit: %v", bridgeClientTaskID, jobID, abortErr)
	}
	return nil
}

func UpdateTaskJobStatus(ctx context.Context, db *gorm.DB, jobID uint, status models.TaskJobStatus) error {
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	return db.WithContext(dbCtx).Model(&models.TaskJob{}).
		Where("id = ? AND status IN ?", jobID, nonTerminalTaskJobStatuses()).
		Update("status", status).Error
}

func UpdateTaskJobPhase(
	ctx context.Context,
	db *gorm.DB,
	jobID uint,
	status models.TaskJobStatus,
	phase string,
	estimatedCompletionAt *time.Time,
) error {
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	updates := map[string]interface{}{
		"status": status,
		"phase":  phase,
	}
	if estimatedCompletionAt != nil {
		updates["estimated_completion_at"] = *estimatedCompletionAt
	} else {
		updates["estimated_completion_at"] = nil
	}
	// Only advance non-terminal jobs so a concurrent abort cannot be overwritten
	// back to in_progress after the failure record transaction commits.
	return db.WithContext(dbCtx).Model(&models.TaskJob{}).
		Where("id = ? AND status IN ?", jobID, []models.TaskJobStatus{
			models.TaskJobStatusSubmitted,
			models.TaskJobStatusInProgress,
		}).
		Updates(updates).Error
}

func ResetTaskJobToPending(ctx context.Context, db *gorm.DB, jobID uint) error {
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	return db.WithContext(dbCtx).Model(&models.TaskJob{}).
		Where("id = ? AND status IN ? AND task_call_record_id IS NULL", jobID, []models.TaskJobStatus{
			models.TaskJobStatusSubmitted,
			models.TaskJobStatusInProgress,
		}).
		Updates(map[string]interface{}{
			"status":                  models.TaskJobStatusPendingSubmit,
			"phase":                   "queued",
			"estimated_completion_at": nil,
			"bridge_client_task_id":   nil,
			"started_at":              nil,
		}).Error
}

func nonTerminalTaskJobStatuses() []models.TaskJobStatus {
	return []models.TaskJobStatus{
		models.TaskJobStatusPendingSubmit,
		models.TaskJobStatusSubmitted,
		models.TaskJobStatusInProgress,
	}
}

const taskJobCleanupBatchSize = 200

// DeleteExpiredTerminalTaskJobs deletes one bounded batch of terminal jobs whose
// completed_at is older than retentionDays and that already have a call record.
// Only completed+billed and failed+not_billed jobs are selected.
func DeleteExpiredTerminalTaskJobs(ctx context.Context, db *gorm.DB, retentionDays uint64) (int, error) {
	if retentionDays == 0 {
		return 0, errors.New("retention days must be positive")
	}
	cutoff := time.Now().Add(-time.Duration(retentionDays) * 24 * time.Hour)

	dbCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var deletedIDs []uint
	err := db.WithContext(dbCtx).Transaction(func(tx *gorm.DB) error {
		var ids []uint
		selectBatch := func(status models.TaskJobStatus, billing models.TaskJobBillingStatus) error {
			var batch []uint
			if err := tx.Model(&models.TaskJob{}).
				Select("id").
				Where("status = ? AND billing_status = ?", status, billing).
				Where("task_call_record_id IS NOT NULL").
				Where("completed_at IS NOT NULL").
				Where("completed_at < ?", cutoff).
				Order("completed_at ASC, id ASC").
				Limit(taskJobCleanupBatchSize).
				Pluck("id", &batch).Error; err != nil {
				return err
			}
			ids = append(ids, batch...)
			return nil
		}
		if err := selectBatch(models.TaskJobStatusCompleted, models.TaskJobBillingBilled); err != nil {
			return err
		}
		if err := selectBatch(models.TaskJobStatusFailed, models.TaskJobBillingNotBilled); err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		if len(ids) > taskJobCleanupBatchSize {
			ids = ids[:taskJobCleanupBatchSize]
		}
		result := tx.Where("id IN ?", ids).Delete(&models.TaskJob{})
		if result.Error != nil {
			return result.Error
		}
		deletedIDs = ids
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, id := range deletedIDs {
		if removeErr := DeleteTaskResultJobDir(id); removeErr != nil {
			log.Errorf("delete task result dir for job %d failed: %v", id, removeErr)
		}
	}
	return len(deletedIDs), nil
}

// RunTaskJobRetentionCleanup repeatedly deletes expired terminal jobs until a
// batch deletes fewer than the batch size or an error occurs.
func RunTaskJobRetentionCleanup(ctx context.Context, db *gorm.DB, retentionDays uint64) (int, error) {
	total := 0
	for {
		deleted, err := DeleteExpiredTerminalTaskJobs(ctx, db, retentionDays)
		if err != nil {
			return total, err
		}
		total += deleted
		if deleted < taskJobCleanupBatchSize {
			return total, nil
		}
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		default:
		}
	}
}

// TaskJobRetentionCutoff returns the earliest completed_at that remains readable
// under the configured retention window.
func TaskJobRetentionCutoff(retentionDays uint64) time.Time {
	return time.Now().Add(-time.Duration(retentionDays) * 24 * time.Hour)
}
