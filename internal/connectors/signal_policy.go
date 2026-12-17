package connectors

import (
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
)

type SignalTier string

const (
	SignalDirectSelf        SignalTier = "direct_self"
	SignalPersonalContract  SignalTier = "personal_contract"
	SignalAttentionAndMedia SignalTier = "attention_and_media"
	SignalSensorTelemetry   SignalTier = "sensor_telemetry"
)

type SignalPolicy struct {
	Tier                 SignalTier
	SkipSingleExtraction bool
	CoalesceEpisode      bool
	LazyVisionParse      bool
	SpeakerGuard         bool
}

// ClassifySourceSignal treats unverified speech as external. An X branch
// identifies the account being read. Neither branch nor title proves authorship.
func ClassifySourceSignal(connector, role, branch, mediaType, title string) SignalPolicy {
	connector = strings.ToLower(strings.TrimSpace(connector))
	role = strings.ToLower(strings.TrimSpace(role))
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	passive := SignalPolicy{
		Tier: SignalAttentionAndMedia, SkipSingleExtraction: true, CoalesceEpisode: true,
		LazyVisionParse: strings.HasPrefix(mediaType, "image/") || strings.HasPrefix(mediaType, "video/"),
	}
	switch connector {
	case "actions", "corrections", "memory-input":
		return SignalPolicy{Tier: SignalPersonalContract, SkipSingleExtraction: true}
	case "x":
		if role == "user" {
			return SignalPolicy{Tier: SignalDirectSelf}
		}
		// This includes legacy likes, bookmarks and public posts without a role.
		return passive
	case "location", "gps", "geofence", "sensor", "health-telemetry", "screen-heartbeat":
		role = "sensor_telemetry"
	case "photo-album", "screen-capture", "browsing-history", "wechat-group-passive":
		return passive
	}
	switch role {
	case "sensor_telemetry":
		passive.Tier = SignalSensorTelemetry
		return passive
	case "group_bystander", "attention_footprint", "passive_media", "album_asset", "screen_frame", "x_reference":
		return passive
	case "email", "direct_peer", "transcript_other":
		return SignalPolicy{Tier: SignalPersonalContract, SpeakerGuard: true}
	}
	switch connector {
	case "desk", "telegram", "capture", "desk-incomplete":
		return SignalPolicy{Tier: SignalDirectSelf}
	case "email", "gmail", "imap", "calendar", "google-calendar":
		return SignalPolicy{Tier: SignalPersonalContract, SpeakerGuard: true}
	}
	if role == "user" {
		return SignalPolicy{Tier: SignalDirectSelf}
	}
	return SignalPolicy{Tier: SignalPersonalContract, SpeakerGuard: true}
}

// ClassifyExtractionSignal applies transport evidence before splitting a source
// into windows or entering the imported-conversation path. Search stays intact.
func ClassifyExtractionSignal(source memory.SourceResult) SignalPolicy {
	var role, branch string
	if source.Context != nil {
		role, branch = source.Context.Role, source.Context.Branch
	}
	src := source.Source
	policy := ClassifySourceSignal(src.Connector, role, branch, src.MediaType, src.Title)
	if policy.SkipSingleExtraction || source.Context == nil || source.Context.Mail == nil {
		return policy
	}
	h := source.Context.Mail
	if h.Sent {
		return policy
	}
	mail := ParsedEmail{From: h.From, Subject: src.Title, BodyText: src.Text}
	if (h.Bulk || IsAutomatedSocialNoise(h.From, src.Title, h.AutoSubmitted, h.Precedence, h.ListID)) && classifyMail(mail, h, nil) != EmailHighValue {
		policy.Tier = SignalAttentionAndMedia
		policy.SkipSingleExtraction = true
	}
	return policy
}
