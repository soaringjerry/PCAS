package connectors

import "testing"

func TestDirectWordsAndExternalSpeakersRemainExtractable(t *testing.T) {
	for _, tc := range []struct {
		connector, role string
		tier            SignalTier
	}{
		{"desk", "", SignalDirectSelf}, {"telegram", "", SignalDirectSelf},
		{"capture", "", SignalDirectSelf}, {"desk-incomplete", "", SignalDirectSelf},
		{"x", "user", SignalDirectSelf}, {"wechat", "user", SignalDirectSelf},
		{"transcript", "user", SignalDirectSelf}, {"gmail", "external", SignalPersonalContract},
		{"calendar", "", SignalPersonalContract}, {"imap", "email", SignalPersonalContract},
		{"wechat", "direct_peer", SignalPersonalContract}, {"transcript", "transcript_other", SignalPersonalContract},
	} {
		got := ClassifySourceSignal(tc.connector, tc.role, "owner", "image/jpeg", "X 点赞 example")
		if got.Tier != tc.tier || got.SkipSingleExtraction || got.LazyVisionParse || got.SpeakerGuard != (tc.tier == SignalPersonalContract) {
			t.Errorf("%+v: %+v", tc, got)
		}
	}
}

func TestPassiveSourcesCoalesceAndOnlyVisualMediaDeferVision(t *testing.T) {
	check := func(connector, role, title string, tier SignalTier) {
		t.Helper()
		for media, lazy := range map[string]bool{"image/png": true, "video/mp4": true, "text/plain": false} {
			got := ClassifySourceSignal(connector, role, "owner", media, title)
			if got.Tier != tier || !got.SkipSingleExtraction || !got.CoalesceEpisode || got.LazyVisionParse != lazy {
				t.Errorf("%s/%s/%s: %+v", connector, role, title, got)
			}
		}
	}
	for _, title := range []string{"X 点赞 example", "X 收藏 example", "X 转推 example", "X 公开推文 example"} {
		check("x", "", title, SignalAttentionAndMedia)
	}
	for _, connector := range []string{"wechat-group-passive", "photo-album", "screen-capture", "browsing-history"} {
		check(connector, "", "", SignalAttentionAndMedia)
	}
	for _, role := range []string{"group_bystander", "attention_footprint", "passive_media", "album_asset", "screen_frame"} {
		check("chat", role, "", SignalAttentionAndMedia)
	}
	for _, connector := range []string{"location", "gps", "geofence", "sensor", "health-telemetry", "screen-heartbeat"} {
		check(connector, "", "", SignalSensorTelemetry)
	}
	check("phone", "sensor_telemetry", "", SignalSensorTelemetry)
}
