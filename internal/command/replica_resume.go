package command

import (
	"context"
	"errors"
	"io/fs"
	"strings"

	"github.com/ViceMe-AI/cli/internal/api"
	"github.com/ViceMe-AI/cli/internal/output"
	"github.com/ViceMe-AI/cli/internal/replicapublication"
	"github.com/spf13/cobra"
)

func newReplicaResumeCommand(runtime *Runtime) *cobra.Command {
	var confirmationVersion string
	var autoApplyCreator bool
	command := &cobra.Command{
		Use:   "resume <publication-or-request-id>",
		Short: "Resume missing Website Replica upload or processing steps",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			result, err := resumeWebsiteReplicaPublication(
				command.Context(), runtime, strings.TrimSpace(args[0]), strings.TrimSpace(confirmationVersion), autoApplyCreator,
			)
			if err != nil {
				return err
			}
			return runtime.business(result)
		},
	}
	command.Flags().StringVar(&confirmationVersion, "confirm", "", "exact final-review confirmation version for a local request")
	command.Flags().BoolVar(&autoApplyCreator, "auto-apply-creator", false, "authorize one idempotent creator application for a local request")
	return command
}

func newReplicaCancelCommand(runtime *Runtime) *cobra.Command {
	return &cobra.Command{
		Use:   "cancel <publication-or-request-id>",
		Short: "Cancel a local review or Website Replica Publication before activation",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			result, err := cancelWebsiteReplicaPublication(command.Context(), runtime, strings.TrimSpace(args[0]))
			if err != nil {
				return err
			}
			return runtime.business(result)
		},
	}
}

func resumeWebsiteReplicaPublication(
	ctx context.Context,
	runtime *Runtime,
	publicationOrRequestID string,
	confirmationVersion string,
	autoApplyCreator bool,
) (replicaPublicationPresentation, error) {
	if err := requireReplicaPublicationCN(runtime); err != nil {
		return replicaPublicationPresentation{}, err
	}
	if !replicaUUIDPattern.MatchString(publicationOrRequestID) {
		return replicaPublicationPresentation{}, output.Validation("REPLICA_PUBLICATION_ID_INVALID", "Website Replica Publication or request ID must be a UUID")
	}
	if confirmationVersion != "" && !replicaConfirmationVersionPattern.MatchString(confirmationVersion) {
		return replicaPublicationPresentation{}, output.Validation("REPLICA_PUBLICATION_CONFIRMATION_INVALID", "--confirm must be the exact wrv1 confirmation version")
	}
	store := replicaPublicationStore(runtime)
	if err := store.CleanupExpiredArtifacts(); err != nil {
		return replicaPublicationPresentation{}, err
	}
	pending, found, err := loadReplicaPublicationPending(store, publicationOrRequestID)
	if err != nil {
		return replicaPublicationPresentation{}, err
	}
	if found {
		return resumeLocalReplicaPublication(ctx, runtime, store, publicationOrRequestID, pending, confirmationVersion, autoApplyCreator)
	}
	if confirmationVersion != "" || autoApplyCreator {
		return replicaPublicationPresentation{}, output.Validation(
			"REPLICA_PUBLICATION_RECOVERY_NOT_FOUND",
			"no matching local Website Replica request exists for the requested confirmation or creator authorization",
		)
	}
	publicationID := publicationOrRequestID
	progress(runtime, "Reading authoritative Website Replica Publication status")
	publication, err := runtime.client().GetWebsiteReplicaPublication(ctx, publicationID)
	if err != nil {
		return replicaPublicationPresentation{}, err
	}
	if publication.Status == "DRAFT" {
		return replicaPublicationPresentation{}, output.Validation(
			"REPLICA_PUBLICATION_RECOVERY_NOT_FOUND",
			"this draft needs its original frozen source, but no matching local recovery state exists",
		).WithDetails(map[string]any{
			"publicationId": publication.ID, "statusUrl": publication.StatusURL,
		}).WithHint("return to the original project and CLI profile, or cancel this draft before rebuilding it")
	}
	if publication.Status == "FAILED" && publication.Failure != nil && publication.Failure.Retryable && hasReplicaPublicationAction(publication, "RETRY") {
		progress(runtime, "Retrying Website Replica Publication processing")
		publication, err = runtime.client().RetryWebsiteReplicaPublication(ctx, publicationID)
		if err != nil {
			return replicaPublicationPresentation{}, err
		}
	}
	return presentReplicaPublication(publication), nil
}

func resumeLocalReplicaPublication(
	ctx context.Context,
	runtime *Runtime,
	store replicapublication.Store,
	publicationOrRequestID string,
	pending replicapublication.Pending,
	confirmationVersion string,
	autoApplyCreator bool,
) (_ replicaPublicationPresentation, returnErr error) {
	pending, found, lock, err := lockAndReloadReplicaPublicationPending(store, pending, func() (replicapublication.Pending, bool, error) {
		return loadReplicaPublicationPending(store, publicationOrRequestID)
	})
	if err != nil {
		return replicaPublicationPresentation{}, err
	}
	defer func() { returnErr = errors.Join(returnErr, lock.Unlock()) }()
	if !found {
		return replicaPublicationPresentation{}, output.Validation("REPLICA_PUBLICATION_RECOVERY_NOT_FOUND", "local Website Replica recovery state no longer exists")
	}
	if pending.Publication != nil {
		if confirmationVersion != "" || autoApplyCreator {
			return replicaPublicationPresentation{}, output.Validation(
				"REPLICA_PUBLICATION_ALREADY_CREATED",
				"confirmation and creator-application flags apply only before platform takeover",
			)
		}
		progress(runtime, "Reading authoritative Website Replica Publication status")
		publication, err := runtime.client().GetWebsiteReplicaPublication(ctx, pending.Publication.ID)
		if err != nil {
			return replicaPublicationPresentation{}, err
		}
		return driveReplicaPublication(ctx, runtime, store, pending, publication, true)
	}
	if autoApplyCreator && !pending.AutoApplyCreator {
		pending, err = authorizePendingReplicaCreatorApplication(store, pending)
		if err != nil {
			return replicaPublicationPresentation{}, err
		}
		confirmationVersion = ""
	}
	if !runtime.deps.Now().Before(pending.ArtifactExpiresAt) && pending.ConfirmedAt == nil {
		if confirmationVersion != "" {
			return replicaPublicationPresentation{}, expiredReplicaPublicationConfirmationError(store, pending)
		}
		hint := "run replica publish again from the original project to preview and freeze fresh artifacts; the existing request identity will be reused"
		if autoApplyCreator {
			hint = "rerun replica publish from the original project with --auto-apply-creator to preview and freeze fresh artifacts; the existing request identity will be reused"
		}
		return replicaPublicationPresentation{}, output.Validation(
			"REPLICA_PUBLICATION_ARTIFACT_EXPIRED",
			"the local Website Replica recovery artifacts expired and were removed",
		).WithDetails(map[string]any{
			"clientRequestId": pending.ClientRequestID,
			"cancelCommand":   "viceme replica cancel " + pending.ClientRequestID,
		}).WithHint(hint)
	}

	if confirmationVersion != "" {
		pending, err = confirmPendingReplicaPublication(runtime, store, pending, confirmationVersion)
		if err != nil {
			return replicaPublicationPresentation{}, err
		}
	}
	return createAndDriveReplicaPublication(ctx, runtime, store, pending)
}

func authorizePendingReplicaCreatorApplication(
	store replicapublication.Store,
	pending replicapublication.Pending,
) (replicapublication.Pending, error) {
	pending.AutoApplyCreator = true
	pending.Confirmation = nil
	pending.ConfirmedAt = nil
	if err := store.Save(&pending); err != nil {
		return replicapublication.Pending{}, err
	}
	return pending, nil
}

func cancelWebsiteReplicaPublication(ctx context.Context, runtime *Runtime, publicationOrRequestID string) (any, error) {
	if err := requireReplicaPublicationCN(runtime); err != nil {
		return nil, err
	}
	if !replicaUUIDPattern.MatchString(publicationOrRequestID) {
		return nil, output.Validation("REPLICA_PUBLICATION_ID_INVALID", "Website Replica Publication or request ID must be a UUID")
	}
	store := replicaPublicationStore(runtime)
	if err := store.CleanupExpiredArtifacts(); err != nil {
		return nil, err
	}
	pending, found, err := loadReplicaPublicationPending(store, publicationOrRequestID)
	if err != nil {
		return nil, err
	}
	if found {
		return cancelLocalReplicaPublication(ctx, runtime, store, publicationOrRequestID, pending)
	}
	progress(runtime, "Cancelling Website Replica Publication")
	publication, err := runtime.client().CancelWebsiteReplicaPublication(ctx, publicationOrRequestID)
	if err != nil {
		return nil, err
	}
	return presentReplicaPublication(publication), nil
}

func cancelLocalReplicaPublication(
	ctx context.Context,
	runtime *Runtime,
	store replicapublication.Store,
	publicationOrRequestID string,
	pending replicapublication.Pending,
) (_ any, returnErr error) {
	pending, found, lock, err := lockAndReloadReplicaPublicationPending(store, pending, func() (replicapublication.Pending, bool, error) {
		return loadReplicaPublicationPending(store, publicationOrRequestID)
	})
	if err != nil {
		return nil, err
	}
	defer func() { returnErr = errors.Join(returnErr, lock.Unlock()) }()
	if !found {
		return nil, output.Validation("REPLICA_PUBLICATION_RECOVERY_NOT_FOUND", "local Website Replica recovery state no longer exists")
	}
	if pending.Publication == nil && pending.ConfirmedAt != nil {
		progress(runtime, "Reconciling the confirmed Website Replica request before cancellation")
		pending, err = reconcileReplicaPublicationForCancellation(ctx, runtime, store, pending)
		if err != nil {
			return nil, err
		}
	}
	if pending.Publication == nil {
		progress(runtime, "Cancelling local Website Replica final review")
		if err := store.DeleteRecovery(pending); err != nil {
			return nil, err
		}
		return replicaLocalCancellationPresentation{
			ClientRequestID: pending.ClientRequestID, Status: "CANCELLED",
			Message:                  "Local Website Replica final review was cancelled; no Publication was created.",
			RemotePublicationCreated: false, ArtifactsRemoved: true,
		}, nil
	}
	progress(runtime, "Cancelling Website Replica Publication")
	publication, err := runtime.client().CancelWebsiteReplicaPublication(ctx, pending.Publication.ID)
	if err != nil {
		return nil, err
	}
	return synchronizeReplicaPublication(runtime, store, pending, publication)
}

func reconcileReplicaPublicationForCancellation(
	ctx context.Context,
	runtime *Runtime,
	store replicapublication.Store,
	pending replicapublication.Pending,
) (replicapublication.Pending, error) {
	request, err := replicaPublicationCreateRequest(pending)
	if err != nil {
		return replicapublication.Pending{}, err
	}
	client := runtime.client()
	response, err := client.CreateWebsiteReplicaPublication(ctx, request)
	if err != nil {
		return replicapublication.Pending{}, err
	}
	if response.Outcome == "ACTION_REQUIRED" {
		if response.ClientRequestID != pending.ClientRequestID || response.Market != pending.Market {
			return replicapublication.Pending{}, invalidReplicaResponse("Website Replica cancellation recovery does not match the local request")
		}
		if response.NextAction.PublicationID == "" {
			return pending, nil
		}
		if !replicaUUIDPattern.MatchString(response.NextAction.PublicationID) {
			return replicapublication.Pending{}, invalidReplicaResponse("Website Replica cancellation recovery returned an invalid Publication identity")
		}
		publication, err := client.GetWebsiteReplicaPublication(ctx, response.NextAction.PublicationID)
		if err != nil {
			return replicapublication.Pending{}, err
		}
		if response.NextAction.Kind == "CHECK_STATUS" && publication.StatusURL != response.NextAction.StatusURL {
			return replicapublication.Pending{}, invalidReplicaResponse("Website Replica cancellation recovery returned a mismatched status action")
		}
		pending.Publication = publicationReference(publication)
		if err := validateReplicaPublicationRecovery(pending, publication); err != nil {
			return replicapublication.Pending{}, err
		}
		pending.TakenOver = replicaPublicationTakenOver(publication)
	} else {
		pending, _, err = acceptReadyReplicaPublication(pending, response)
		if err != nil {
			return replicapublication.Pending{}, err
		}
	}
	if err := store.Save(&pending); err != nil {
		return replicapublication.Pending{}, err
	}
	return pending, nil
}

func replicaPublicationLockScopeChanged() error {
	return output.Validation(
		"REPLICA_PUBLICATION_RECOVERY_CHANGED",
		"local Website Replica recovery state changed while its operation lock was being acquired",
	).WithHint("retry the same recovery command")
}

func loadReplicaPublicationPending(store replicapublication.Store, publicationOrRequestID string) (replicapublication.Pending, bool, error) {
	pending, found, err := store.LoadClientRequest(publicationOrRequestID)
	if err != nil || found {
		return pending, found, err
	}
	return store.LoadPublication(publicationOrRequestID)
}

func driveReplicaPublication(ctx context.Context, runtime *Runtime, store replicapublication.Store, pending replicapublication.Pending, publication api.WebsiteReplicaPublication, allowRetry bool) (replicaPublicationPresentation, error) {
	for step := 0; step < 5; step++ {
		if err := validateReplicaPublicationRecovery(pending, publication); err != nil {
			return replicaPublicationPresentation{}, err
		}
		if publication.Status == "DRAFT" {
			if err := validateLocalReplicaPublicationConfirmation(pending); err != nil {
				return replicaPublicationPresentation{}, err
			}
		}
		if publication.Status != "DRAFT" {
			if publication.Status == "FAILED" && allowRetry && publication.Failure != nil && publication.Failure.Retryable && hasReplicaPublicationAction(publication, "RETRY") {
				progress(runtime, "Retrying Website Replica Publication processing")
				retried, err := runtime.client().RetryWebsiteReplicaPublication(ctx, publication.ID)
				if err != nil {
					return replicaPublicationPresentation{}, withReplicaPublicationRecovery(err, publication)
				}
				publication = retried
				allowRetry = false
				continue
			}
			return synchronizeReplicaPublication(runtime, store, pending, publication)
		}

		pending.Publication = publicationReference(publication)
		if err := store.Save(&pending); err != nil {
			return replicaPublicationPresentation{}, err
		}
		if publication.Page != nil {
			switch publication.Page.Status {
			case "WAITING_UPLOAD":
				if !runtime.deps.Now().Before(pending.ArtifactExpiresAt) {
					cleanupErr := store.DeleteArtifact(pending)
					return replicaPublicationPresentation{}, output.Validation(
						"REPLICA_PUBLICATION_ARTIFACT_EXPIRED",
						"the recoverable upload window expired and the frozen artifacts were removed",
					).WithDetails(replicaRecoveryDetails(publication)).WithHint(
						"cancel this draft, then run replica publish again to preview, freeze, and confirm a new Publication",
					).WithCause(cleanupErr)
				}
				if !hasReplicaPublicationAction(publication, "AUTHORIZE_PAGE_UPLOAD") {
					return presentReplicaPublication(publication), nil
				}
				authorization, err := runtime.client().AuthorizeWebsiteReplicaPublicationPageUpload(ctx, publication.ID)
				if err != nil {
					return replicaPublicationPresentation{}, withReplicaPublicationRecovery(err, publication)
				}
				file, err := store.OpenPageArtifact(pending)
				if err != nil {
					return replicaPublicationPresentation{}, withReplicaPublicationRecovery(err, publication)
				}
				progress(runtime, "Uploading frozen Website Replica page")
				uploadErr := runtime.client().PutUpload(ctx, api.UploadAuthorization{
					Method: authorization.Upload.Method, URL: authorization.Upload.URL,
					ExpiresAt: authorization.Upload.ExpiresAt, Headers: authorization.Upload.Headers,
				}, file, pending.Request.Page.SizeBytes)
				closeErr := file.Close()
				if errors.Is(closeErr, fs.ErrClosed) {
					closeErr = nil
				}
				if uploadErr != nil || closeErr != nil {
					return replicaPublicationPresentation{}, withReplicaPublicationRecovery(errors.Join(uploadErr, closeErr), publication)
				}
				progress(runtime, "Verifying uploaded Website Replica page")
				completed, err := runtime.client().CompleteWebsiteReplicaPublicationPageUpload(ctx, publication.ID)
				if err != nil {
					return replicaPublicationPresentation{}, withReplicaPublicationRecovery(err, publication)
				}
				publication = completed
				if publication.Page == nil || (publication.Page.Status != "VERIFIED" && publication.Page.Status != "FAILED") {
					return synchronizeReplicaPublication(runtime, store, pending, publication)
				}
			case "UPLOADED", "VALIDATING":
				if !hasReplicaPublicationAction(publication, "COMPLETE_PAGE_UPLOAD") {
					return presentReplicaPublication(publication), nil
				}
				progress(runtime, "Resuming Website Replica page verification")
				completed, err := runtime.client().CompleteWebsiteReplicaPublicationPageUpload(ctx, publication.ID)
				if err != nil {
					return replicaPublicationPresentation{}, withReplicaPublicationRecovery(err, publication)
				}
				publication = completed
				if publication.Page == nil || (publication.Page.Status != "VERIFIED" && publication.Page.Status != "FAILED") {
					return synchronizeReplicaPublication(runtime, store, pending, publication)
				}
			case "VERIFIED":
			case "ACTIVATED":
				return replicaPublicationPresentation{}, invalidReplicaResponse("draft Website Replica Publication exposed an activated page")
			case "FAILED":
			default:
				return replicaPublicationPresentation{}, invalidReplicaResponse("Website Replica Publication exposed an unknown page state")
			}
		}
		switch publication.Source.Status {
		case "WAITING_UPLOAD":
			if !runtime.deps.Now().Before(pending.ArtifactExpiresAt) {
				cleanupErr := store.DeleteArtifact(pending)
				return replicaPublicationPresentation{}, output.Validation(
					"REPLICA_PUBLICATION_ARTIFACT_EXPIRED",
					"the recoverable upload window expired and the frozen source was removed",
				).WithDetails(replicaRecoveryDetails(publication)).WithHint(
					"cancel this draft, then run replica publish again to preview, freeze, and confirm a new Publication",
				).WithCause(cleanupErr)
			}
			if !hasReplicaPublicationAction(publication, "AUTHORIZE_SOURCE_UPLOAD") {
				return presentReplicaPublication(publication), nil
			}
			authorization, err := runtime.client().AuthorizeWebsiteReplicaPublicationSourceUpload(ctx, publication.ID)
			if err != nil {
				return replicaPublicationPresentation{}, withReplicaPublicationRecovery(err, publication)
			}
			file, err := store.OpenArtifact(pending)
			if err != nil {
				return replicaPublicationPresentation{}, withReplicaPublicationRecovery(err, publication)
			}
			progress(runtime, "Uploading frozen Website Replica source")
			uploadErr := runtime.client().PutUpload(ctx, api.UploadAuthorization{
				Method: authorization.Upload.Method, URL: authorization.Upload.URL,
				ExpiresAt: authorization.Upload.ExpiresAt, Headers: authorization.Upload.Headers,
			}, file, pending.SourceArchive.SizeBytes)
			closeErr := file.Close()
			if errors.Is(closeErr, fs.ErrClosed) {
				closeErr = nil
			}
			if uploadErr != nil || closeErr != nil {
				return replicaPublicationPresentation{}, withReplicaPublicationRecovery(errors.Join(uploadErr, closeErr), publication)
			}
			progress(runtime, "Verifying uploaded Website Replica source")
			completed, err := runtime.client().CompleteWebsiteReplicaPublicationSourceUpload(ctx, publication.ID)
			if err != nil {
				return replicaPublicationPresentation{}, withReplicaPublicationRecovery(err, publication)
			}
			publication = completed
			if publication.Source.Status != "VERIFIED" {
				return synchronizeReplicaPublication(runtime, store, pending, publication)
			}
		case "UPLOADED", "VALIDATING":
			if !hasReplicaPublicationAction(publication, "COMPLETE_SOURCE_UPLOAD") {
				return presentReplicaPublication(publication), nil
			}
			progress(runtime, "Resuming Website Replica source verification")
			completed, err := runtime.client().CompleteWebsiteReplicaPublicationSourceUpload(ctx, publication.ID)
			if err != nil {
				return replicaPublicationPresentation{}, withReplicaPublicationRecovery(err, publication)
			}
			publication = completed
			if publication.Source.Status != "VERIFIED" {
				return synchronizeReplicaPublication(runtime, store, pending, publication)
			}
		case "VERIFIED":
		case "ACTIVATED":
			return replicaPublicationPresentation{}, invalidReplicaResponse("draft Website Replica Publication exposed an activated source")
		case "FAILED":
			return synchronizeReplicaPublication(runtime, store, pending, publication)
		default:
			return replicaPublicationPresentation{}, invalidReplicaResponse("Website Replica Publication exposed an unknown source state")
		}
		if publication.Status == "DRAFT" && publication.Source.Status == "VERIFIED" &&
			(publication.Page == nil || publication.Page.Status == "VERIFIED" || publication.Page.Status == "FAILED") {
			if !hasReplicaPublicationAction(publication, "SUBMIT") {
				return presentReplicaPublication(publication), nil
			}
			progress(runtime, "Submitting Website Replica Publication for asynchronous processing")
			submitted, err := runtime.client().SubmitWebsiteReplicaPublication(ctx, publication.ID)
			if err != nil {
				return replicaPublicationPresentation{}, withReplicaPublicationRecovery(err, publication)
			}
			publication = submitted
			continue
		}
	}
	return replicaPublicationPresentation{}, output.Internal("REPLICA_PUBLICATION_STATE_STALLED", "Website Replica Publication did not reach a stable recoverable state", nil)
}

func synchronizeReplicaPublication(runtime *Runtime, store replicapublication.Store, pending replicapublication.Pending, publication api.WebsiteReplicaPublication) (replicaPublicationPresentation, error) {
	if err := validateReplicaPublicationRecovery(pending, publication); err != nil {
		return replicaPublicationPresentation{}, err
	}
	pending.Publication = publicationReference(publication)
	if replicaPublicationTakenOver(publication) {
		pending.TakenOver = true
	}
	if err := store.Save(&pending); err != nil {
		return replicaPublicationPresentation{}, replicaPublicationStateSaveError(runtime, store, pending, publication, err)
	}

	bindingStore := replicaBindingStore(runtime)
	shouldBind := pending.TakenOver || publication.Status == "PUBLISHED" || publication.Status == "PUBLISHED_DEGRADED"
	if publication.Status == "CANCELLED" && !shouldBind {
		_, found, err := bindingStore.Load(pending.ProjectPath)
		if err != nil {
			return replicaPublicationPresentation{}, err
		}
		shouldBind = found
	}
	var synchronizationErr error
	if shouldBind {
		synchronizationErr = bindingStore.Save(pending.ProjectPath, pending, publication)
	}

	if pending.TakenOver || publication.Status == "CANCELLED" {
		synchronizationErr = errors.Join(synchronizationErr, store.DeleteArtifact(pending))
	}
	if synchronizationErr != nil {
		return replicaPublicationPresentation{}, synchronizationErr
	}
	finishedLocally := publication.Status == "PUBLISHED" || publication.Status == "PUBLISHED_DEGRADED" || publication.Status == "CANCELLED" ||
		(publication.Status == "FAILED" && !hasReplicaPublicationAction(publication, "RETRY"))
	if finishedLocally {
		if err := store.Delete(pending); err != nil {
			return replicaPublicationPresentation{}, err
		}
	}
	return presentReplicaPublication(publication), nil
}

func replicaPublicationStateSaveError(
	runtime *Runtime,
	store replicapublication.Store,
	pending replicapublication.Pending,
	publication api.WebsiteReplicaPublication,
	saveErr error,
) error {
	if !pending.TakenOver {
		return saveErr
	}
	err := errors.Join(
		saveErr,
		replicaBindingStore(runtime).Save(pending.ProjectPath, pending, publication),
		store.DeleteArtifact(pending),
	)
	return withReplicaPublicationRecovery(err, publication)
}

func replicaPublicationTakenOver(publication api.WebsiteReplicaPublication) bool {
	return publication.Status == "PROCESSING" || publication.Status == "PUBLISHED" || publication.Status == "PUBLISHED_DEGRADED" ||
		((publication.Status == "FAILED" || publication.Status == "CANCELLED") && publication.SubmittedAt != nil)
}

func publicationReference(publication api.WebsiteReplicaPublication) *replicapublication.PublicationReference {
	return &replicapublication.PublicationReference{ID: publication.ID, Status: publication.Status, StatusURL: publication.StatusURL}
}

func hasReplicaPublicationAction(publication api.WebsiteReplicaPublication, action string) bool {
	for _, candidate := range publication.AllowedActions {
		if candidate == action {
			return true
		}
	}
	return false
}

func validateReplicaPublicationRecovery(pending replicapublication.Pending, publication api.WebsiteReplicaPublication) error {
	if pending.Publication == nil || publication.ID != pending.Publication.ID || publication.ClientRequestID != pending.ClientRequestID ||
		publication.Market != pending.Market || publication.Source.Digest != pending.SourceArchive.Digest ||
		publication.Source.SizeBytes != pending.SourceArchive.SizeBytes {
		return invalidReplicaResponse("Website Replica Publication recovery does not match the frozen local request")
	}
	if (pending.Request.Page == nil) != (publication.Page == nil) ||
		(pending.Request.Page != nil && (publication.Page.Digest != pending.Request.Page.Digest || publication.Page.SizeBytes != pending.Request.Page.SizeBytes)) {
		return invalidReplicaResponse("Website Replica Publication recovery does not match the frozen local page")
	}
	if pending.Confirmation != nil {
		review := pending.Confirmation.Review
		if publication.MerchantAccountID != review.MerchantAccountID ||
			(publication.Result != nil && publication.Result.WorkURL != review.WorkURL) {
			return invalidReplicaResponse("Website Replica Publication recovery does not match the confirmed target")
		}
	}
	if pending.Target != nil {
		target := pending.Target
		if publication.MerchantAccountID != target.MerchantAccountID || publication.WorkID != target.WorkID ||
			publication.ReplicaID != target.ReplicaID || (publication.Result != nil && publication.Result.WorkURL != target.WorkURL) ||
			(target.ProductID != nil && publication.Result != nil && publication.Result.Product.ID != *target.ProductID) {
			return invalidReplicaResponse("Website Replica Publication recovery does not match the resolved target")
		}
	}
	if publication.Result != nil {
		expectedCurrency := "CNY"
		if pending.Market == "GLOBAL" {
			expectedCurrency = "USD"
		}
		if publication.Result.Product.Title != pending.Request.Title ||
			publication.Result.Product.Currency != expectedCurrency || publication.Result.Product.PriceCents != pending.Request.PriceCents {
			return invalidReplicaResponse("Website Replica Publication result does not match the confirmed product metadata")
		}
	}
	return nil
}

func withReplicaPublicationRecovery(err error, publication api.WebsiteReplicaPublication) error {
	if err == nil {
		return nil
	}
	cliErr := output.AsError(err)
	cliErr.PublicationID = publication.ID
	cliErr.ConsoleURL = publication.StatusURL
	cliErr.WithDetails(replicaRecoveryDetails(publication))
	return cliErr
}

func replicaRecoveryDetails(publication api.WebsiteReplicaPublication) map[string]any {
	return map[string]any{
		"publicationId": publication.ID,
		"status":        publication.Status,
		"statusUrl":     publication.StatusURL,
		"resume":        map[string]string{"command": "viceme replica resume " + publication.ID},
	}
}
