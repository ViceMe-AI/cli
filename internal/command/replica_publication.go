package command

import (
	"context"
	"errors"

	"github.com/ViceMe-AI/cli/internal/api"
	"github.com/ViceMe-AI/cli/internal/output"
	"github.com/ViceMe-AI/cli/internal/replicapublication"
	"github.com/gofrs/flock"
	"github.com/spf13/cobra"
)

type replicaPublicationResume struct {
	Command string `json:"command"`
}

type replicaPublicationPresentation struct {
	Hosting        api.WebsiteReplicaHostingProjection   `json:"hosting"`
	Rollback       api.WebsiteReplicaRollbackProjection  `json:"rollback"`
	PriceCents     int                                   `json:"priceCents"`
	PublicationID  string                                `json:"publicationId"`
	Status         string                                `json:"status"`
	Phase          string                                `json:"phase"`
	Message        string                                `json:"message"`
	StatusURL      string                                `json:"statusUrl"`
	Source         api.WebsiteReplicaPublicationSource   `json:"source"`
	Page           *api.WebsiteReplicaPublicationSource  `json:"page"`
	Failure        *api.WebsiteReplicaPublicationFailure `json:"failure"`
	Result         *api.WebsiteReplicaPublicationResult  `json:"result"`
	AllowedActions []string                              `json:"allowedActions"`
	Resume         replicaPublicationResume              `json:"resume"`
}

type replicaLocalCancellationPresentation struct {
	ClientRequestID          string `json:"clientRequestId"`
	Status                   string `json:"status"`
	Message                  string `json:"message"`
	RemotePublicationCreated bool   `json:"remotePublicationCreated"`
	ArtifactsRemoved         bool   `json:"artifactsRemoved"`
}

func newReplicaStatusCommand(runtime *Runtime) *cobra.Command {
	return &cobra.Command{
		Use:   "status <publication-id>",
		Short: "Get authoritative Website Replica Publication status",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			result, err := statusWebsiteReplicaPublication(command.Context(), runtime, args[0])
			if err != nil {
				return err
			}
			return runtime.business(result)
		},
	}
}

func statusWebsiteReplicaPublication(
	ctx context.Context,
	runtime *Runtime,
	publicationID string,
) (_ replicaPublicationPresentation, returnErr error) {
	if err := requireReplicaPublicationCN(runtime); err != nil {
		return replicaPublicationPresentation{}, err
	}
	if !replicaUUIDPattern.MatchString(publicationID) {
		return replicaPublicationPresentation{}, output.Validation("REPLICA_PUBLICATION_ID_INVALID", "Website Replica Publication ID must be a UUID")
	}
	store := replicaPublicationStore(runtime)
	if err := store.CleanupExpiredArtifacts(); err != nil {
		return replicaPublicationPresentation{}, err
	}
	pending, found, err := store.LoadPublication(publicationID)
	if err != nil {
		return replicaPublicationPresentation{}, err
	}
	if !found {
		publication, err := runtime.client().GetWebsiteReplicaPublication(ctx, publicationID)
		if err != nil {
			return replicaPublicationPresentation{}, err
		}
		return presentReplicaPublication(publication), nil
	}

	pending, found, lock, err := lockAndReloadReplicaPublicationPending(store, pending, func() (replicapublication.Pending, bool, error) {
		return store.LoadPublication(publicationID)
	})
	if err != nil {
		return replicaPublicationPresentation{}, err
	}
	defer func() { returnErr = errors.Join(returnErr, lock.Unlock()) }()
	publication, err := runtime.client().GetWebsiteReplicaPublication(ctx, publicationID)
	if err != nil {
		return replicaPublicationPresentation{}, err
	}
	if !found {
		return presentReplicaPublication(publication), nil
	}
	return synchronizeReplicaPublication(runtime, store, pending, publication)
}

func lockAndReloadReplicaPublicationPending(
	store replicapublication.Store,
	pending replicapublication.Pending,
	reload func() (replicapublication.Pending, bool, error),
) (replicapublication.Pending, bool, *flock.Flock, error) {
	lockedFingerprint := pending.ProjectFingerprint
	lock, err := store.Lock(lockedFingerprint)
	if err != nil {
		return replicapublication.Pending{}, false, nil, err
	}
	reloaded, found, err := reload()
	if err == nil && found && reloaded.ProjectFingerprint != lockedFingerprint {
		err = replicaPublicationLockScopeChanged()
	}
	if err != nil {
		return replicapublication.Pending{}, false, nil, errors.Join(err, lock.Unlock())
	}
	return reloaded, found, lock, nil
}

func presentReplicaPublication(publication api.WebsiteReplicaPublication) replicaPublicationPresentation {
	phase := publication.Status
	message := "Website Replica Publication has not been submitted."
	switch publication.Status {
	case "PROCESSING":
		phase = "SUBMITTED_NOT_PUBLISHED"
		message = "Website Replica Publication was submitted and is not published yet."
	case "PUBLISHED":
		message = "Website Replica publication complete."
	case "PUBLISHED_DEGRADED":
		message = "Website Replica publication complete with degraded hosting: source is published, hosting failed, and the native Work page is active."
		if publication.Hosting.Status == "ACTIVE" {
			message = "Website Replica source remains published; hosting has been repaired. The original degraded publication audit is retained."
		}
	case "FAILED":
		message = "Website Replica Publication failed and was not published."
	case "CANCELLED":
		message = "Website Replica Publication was cancelled and was not published."
	}
	return replicaPublicationPresentation{
		PublicationID: publication.ID,
		Hosting:       publication.Hosting, Rollback: publication.Rollback, PriceCents: publication.PriceCents,
		Status:         publication.Status,
		Phase:          phase,
		Message:        message,
		StatusURL:      publication.StatusURL,
		Source:         publication.Source,
		Page:           publication.Page,
		Failure:        publication.Failure,
		Result:         publication.Result,
		AllowedActions: publication.AllowedActions,
		Resume:         replicaPublicationResume{Command: "viceme replica resume " + publication.ID},
	}
}
