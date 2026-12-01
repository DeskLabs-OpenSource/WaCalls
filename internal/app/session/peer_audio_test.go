package session

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

// A call whose browser leg exists but never opened the "pcm" data channel: every
// frame of the caller's audio is counted as bridge_no_channel, and the summary
// line goes out once, at Info, with every field.
func TestBridgeSummaryCountsFramesWithoutChannel(t *testing.T) {
	const n = 6
	br := &Bridge{}
	fwd := newPeerAudioForwarder("c-bridge", func(callID string) *Bridge {
		if callID != "c-bridge" {
			t.Fatalf("getBridge called with %q", callID)
		}
		return br
	})
	for range n {
		fwd.forward(make([]float32, 960))
	}

	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	fwd.logSummary(log)
	fwd.logSummary(log) // the call can end through two callbacks: still one line

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("want 1 summary line, got %d:\n%s", len(lines), buf.String())
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatal(err)
	}
	if rec["msg"] != "call bridge summary" || rec["level"] != "INFO" || rec["call_id"] != "c-bridge" {
		t.Fatalf("unexpected line: %v", rec)
	}
	want := map[string]float64{
		"bridge_sent": 0, "bridge_no_bridge": 0, "bridge_no_channel": n, "bridge_send_errors": 0,
	}
	for f, exp := range want {
		v, ok := rec[f]
		if !ok {
			t.Errorf("field %s missing", f)
			continue
		}
		if v != exp {
			t.Errorf("%s = %v, want %v", f, v, exp)
		}
	}
}
