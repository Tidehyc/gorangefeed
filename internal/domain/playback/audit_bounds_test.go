package playback

import (
	"strings"
	"testing"
)

func TestAudit_PlaybackQualityEvent_EnforcesUpperBounds(t *testing.T) {
	cases := []struct {
		name string
		ev   PlaybackQualityEvent
	}{
		{
			name: "first_frame_ms exceeds 5m",
			ev:   PlaybackQualityEvent{VideoID: 1, FirstFrameMs: 300_001},
		},
		{
			name: "stutter_count exceeds 1000",
			ev:   PlaybackQualityEvent{VideoID: 1, StutterCount: 1_001},
		},
		{
			name: "stutter_duration_ms exceeds 1h",
			ev:   PlaybackQualityEvent{VideoID: 1, StutterDurationMs: 3_600_001},
		},
		{
			name: "play_duration_ms exceeds 24h",
			ev:   PlaybackQualityEvent{VideoID: 1, PlayDurationMs: 86_400_001},
		},
		{
			name: "video_duration_ms exceeds 24h",
			ev:   PlaybackQualityEvent{VideoID: 1, VideoDurationMs: 86_400_001},
		},
		{
			name: "error_code exceeds 64 chars",
			ev:   PlaybackQualityEvent{VideoID: 1, ErrorCode: strings.Repeat("E", 65)},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.ev.Validate(); err == nil {
				t.Fatalf("Validate() returned nil for out-of-range event: %+v", tc.ev)
			}
		})
	}
}
