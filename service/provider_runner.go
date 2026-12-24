package service

import (
	"context"
	"crynux_as/config"
	"crynux_as/models"
	"crynux_as/provider"
	"errors"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

func RunProviderJob(ctx context.Context, db *gorm.DB, jobID, sharedAPIKeyID uint) {
	cfg := config.GetConfig()
	tried := map[uint]struct{}{sharedAPIKeyID: {}}
	currentKeyID := sharedAPIKeyID
	heldKeyID := sharedAPIKeyID
	defer func() {
		if heldKeyID != 0 {
			GetProviderKeySlots().Release(heldKeyID)
		}
	}()
	switchKey := func(source models.ServiceProvider) bool {
		slots := GetProviderKeySlots()
		slots.Release(heldKeyID)
		heldKeyID = 0
		keys, err := ListEligibleSharedAPIKeys(ctx, db, source)
		if err != nil {
			log.Errorf("provider job %d list keys for switch: %v", jobID, err)
			return false
		}
		next, ok := SelectRandomEligibleKey(keys, tried, slots)
		if !ok || !slots.Reserve(next.ID) {
			return false
		}
		heldKeyID = next.ID
		tried[next.ID] = struct{}{}
		currentKeyID = next.ID
		return true
	}
	attempts := 0

	for {
		job, err := GetTaskJobByID(ctx, db, jobID)
		if err != nil {
			log.Errorf("provider job %d load failed: %v", jobID, err)
			return
		}
		if job.IsTerminal() {
			return
		}
		if time.Now().After(job.CreatedAt.Add(time.Duration(job.QueueTimeout) * time.Second)) {
			_ = FailProviderTaskJob(ctx, db, jobID, &currentKeyID, "provider queue timeout")
			return
		}
		var key models.SharedAPIKey
		err = eligibleSharedKeys(db.WithContext(ctx), job.ExecutionSource.ServiceProvider()).
			First(&key, currentKeyID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if switchKey(job.ExecutionSource.ServiceProvider()) {
				continue
			}
		}
		if err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				log.Errorf("provider job %d load key %d: %v", jobID, currentKeyID, err)
			}
			if failErr := FailProviderTaskJob(ctx, db, jobID, nil, "shared api key unavailable"); failErr != nil {
				log.Errorf("provider job %d fail unavailable key: %v", jobID, failErr)
			}
			GetProviderStreamRegistry().Unregister(jobID)
			return
		}
		reg := GetProviderAdapterRegistry()
		if reg == nil {
			_ = FailProviderTaskJob(ctx, db, jobID, &currentKeyID, "provider adapters not initialized")
			return
		}
		adapter, err := reg.Get(key.ServiceProvider)
		if err != nil {
			_ = FailProviderTaskJob(ctx, db, jobID, &currentKeyID, err.Error())
			return
		}
		secret, err := DecryptSharedAPIKeySecret(&key)
		if err != nil {
			_ = FailProviderTaskJob(ctx, db, jobID, &currentKeyID, "failed to decrypt shared api key")
			return
		}
		streams := GetProviderStreamRegistry()
		sink := func(event provider.StreamEvent) {
			publishProviderJobExecuteStreamEvent(streams, jobID, event)
		}
		attempts++
		result, execErr := adapter.Execute(ctx, secret, job.APIType, job.Model, []byte(job.TaskArgsJSON), jobID, attempts-1, sink)
		ClearBytes(secret)
		if execErr != nil {
			log.Errorf("provider job %d execute error: %v", jobID, execErr)
		}

		if result.HasConfirmedUsage() && len(result.FinalResultJSON) > 0 {
			settleCtx := context.WithoutCancel(ctx)
			if err := recordSharedKeyResult(settleCtx, db, key, true); err != nil {
				log.Errorf("provider job %d clear key %d failures: %v", jobID, currentKeyID, err)
			}
			var owner models.User
			if err := db.WithContext(settleCtx).First(&owner, key.UserID).Error; err != nil {
				log.Errorf("provider job %d load key owner failed: %v", jobID, err)
				_ = FailProviderTaskJob(settleCtx, db, jobID, &currentKeyID, "key owner unavailable after successful upstream")
				return
			}
			if len(result.ImageOutputs) > 0 {
				files := make(map[uint64]ImageResultFile, len(result.ImageOutputs))
				for i, img := range result.ImageOutputs {
					files[uint64(i)] = ImageResultFile{Format: img.Format, Data: img.Data}
				}
				if err := SaveImageResultFiles(jobID, files); err != nil {
					log.Errorf("provider job %d save image results failed: %v", jobID, err)
					_ = FailProviderTaskJob(settleCtx, db, jobID, &currentKeyID, "failed to store image results")
					return
				}
			}
			publicID := provider.PublicStreamResponseID(job.APIType, job.ID, job.PublicID)
			resultJSON, err := provider.RewritePublicResultID(result.FinalResultJSON, publicID)
			if err != nil {
				log.Errorf("provider job %d rewrite public result id failed: %v", jobID, err)
				_ = FailProviderTaskJob(settleCtx, db, jobID, &currentKeyID, "failed to normalize public result id")
				return
			}
			formatted := string(resultJSON)
			raw := formatted
			if err := settleProviderJobWithRetry(ctx, settleCtx, db, job, currentKeyID, owner.ID, owner.Address, raw, formatted, *result.FinalUsage); err != nil {
				log.Errorf("provider job %d settlement abandoned after confirmed usage: %v", jobID, err)
				return
			}
			publishProviderJobSettlementTerminal(streams, jobID, result.FinalUsage)
			streams.Unregister(jobID)
			return
		}

		if errors.Is(ctx.Err(), context.Canceled) || result.ErrorClass == provider.ErrorCancelledByShutdown {
			msg := "provider job cancelled by shutdown"
			if result.ErrorMessage != "" {
				msg = result.ErrorMessage
			}
			_ = FailProviderTaskJob(context.WithoutCancel(ctx), db, jobID, &currentKeyID, msg)
			streams.Unregister(jobID)
			return
		}

		keySpecificUnaccepted := result.AcceptanceKnown &&
			result.Acceptance == provider.AcceptanceDefinitelyUnaccepted &&
			result.KeySpecific
		if keySpecificUnaccepted && !result.PublicOutputBegan {
			if err := recordSharedKeyResult(context.WithoutCancel(ctx), db, key, false); err != nil {
				log.Errorf("provider job %d record unavailable key %d: %v", jobID, currentKeyID, err)
			}
		}

		canSwitch := keySpecificUnaccepted &&
			!result.PublicOutputBegan &&
			attempts < int(cfg.Provider.MaxAttemptsPerJob) &&
			time.Now().Before(job.CreatedAt.Add(time.Duration(job.QueueTimeout)*time.Second))

		if canSwitch && switchKey(job.ExecutionSource.ServiceProvider()) {
			continue
		}

		msg := result.ErrorMessage
		if msg == "" {
			msg = "provider execution failed"
		}
		_ = FailProviderTaskJob(ctx, db, jobID, &currentKeyID, msg)
		streams.Unregister(jobID)
		return
	}
}

// publishProviderJobExecuteStreamEvent forwards Execute-time stream events to
// subscribers. FinalUsage is withheld until settlement commits.
func publishProviderJobExecuteStreamEvent(streams *ProviderStreamRegistry, jobID uint, event provider.StreamEvent) {
	if event.Kind == provider.StreamEventFinalUsage {
		return
	}
	streams.Publish(jobID, ProviderStreamEvent{
		Kind:     string(event.Kind),
		Payload:  append([]byte(nil), event.Payload...),
		Terminal: event.Kind == provider.StreamEventFinish,
		Error:    event.Kind == provider.StreamEventError,
	})
}

// publishProviderJobSettlementTerminal emits FinalUsage then done after settlement commits.
func publishProviderJobSettlementTerminal(streams *ProviderStreamRegistry, jobID uint, usage *provider.NormalizedUsage) {
	provider.EmitFinalUsage(func(event provider.StreamEvent) {
		streams.Publish(jobID, ProviderStreamEvent{
			Kind:     string(event.Kind),
			Payload:  append([]byte(nil), event.Payload...),
			Terminal: true,
		})
	}, usage)
	streams.Publish(jobID, ProviderStreamEvent{Kind: "done", Terminal: true})
}

type providerSettleFunc func(
	ctx context.Context,
	db *gorm.DB,
	job *models.TaskJob,
	sharedAPIKeyID uint,
	keyOwnerUserID uint,
	keyOwnerAddress string,
	rawResultJSON string,
	formattedResultJSON string,
	usage provider.NormalizedUsage,
) error

var settleProviderTaskJobFn providerSettleFunc = SettleProviderTaskJob

// settleProviderJobWithRetry retries settlement until it commits. jobCtx cancellation
// triggers one final short-timeout attempt, then returns the last error.
func settleProviderJobWithRetry(
	jobCtx context.Context,
	settleCtx context.Context,
	db *gorm.DB,
	job *models.TaskJob,
	sharedAPIKeyID uint,
	keyOwnerUserID uint,
	keyOwnerAddress string,
	rawResultJSON string,
	formattedResultJSON string,
	usage provider.NormalizedUsage,
) error {
	for {
		err := settleProviderTaskJobFn(settleCtx, db, job, sharedAPIKeyID, keyOwnerUserID, keyOwnerAddress, rawResultJSON, formattedResultJSON, usage)
		if err == nil {
			return nil
		}
		log.Errorf("provider job %d settlement failed, retrying: %v", job.ID, err)
		select {
		case <-jobCtx.Done():
			finalCtx, cancel := context.WithTimeout(settleCtx, 15*time.Second)
			finalErr := settleProviderTaskJobFn(finalCtx, db, job, sharedAPIKeyID, keyOwnerUserID, keyOwnerAddress, rawResultJSON, formattedResultJSON, usage)
			cancel()
			if finalErr == nil {
				return nil
			}
			return finalErr
		case <-time.After(time.Second):
		}
	}
}
