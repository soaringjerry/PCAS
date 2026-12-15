package persona

import (
	"strings"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
)

// ClassifyObservation preserves the speaker boundary even when a claim
// came from an attention stream or an external speaker.
func ClassifyObservation(r *ObservationRecord, acquisition string) {
	policy := connectors.ClassifySourceSignal(r.Connector, r.SpeakerRole, r.AuthorOrPeer, r.Modality, r.Title)
	r.SignalTier = string(policy.Tier)
	r.Modality, _, _ = strings.Cut(r.Modality, "/")
	if r.Ref.Kind == memory.ClaimKind && acquisition != "direct" {
		r.SpeakerRole = acquisition
	} else if policy.Tier == connectors.SignalDirectSelf && (r.SpeakerRole == "" || r.SpeakerRole == "user") {
		r.SpeakerRole = "owner"
	}
}
