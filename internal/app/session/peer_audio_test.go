package session

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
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

// lockedBuffer is a log sink safe for pion's goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// The healthy bridge: with the "pcm" data channel open, every frame of the
// caller's audio reaches the browser and counts as bridge_sent. Sending them
// writes no log line: the only line at Info is the summary. The default slog
// logger goes to the same sink, as cmd/server does.
func TestBridgeSummaryCountsFramesSentOnOpenChannel(t *testing.T) {
	const n = 8
	logs := &lockedBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	prev := slog.Default()
	slog.SetDefault(log)
	defer slog.SetDefault(prev)

	pc, dc, offer := makeBrowserOffer(t)
	defer func() { _ = pc.Close() }()
	received := make(chan int, n)
	dc.OnMessage(func(msg webrtc.DataChannelMessage) { received <- len(msg.Data) })

	br, answer, err := NewBridge(webrtc.NewAPI(), offer, log)
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	defer br.Close()
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		t.Fatalf("browser SetRemoteDescription: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if ch := br.dc.Load(); ch != nil && ch.ReadyState() == webrtc.DataChannelStateOpen {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the bridge's pcm channel to open")
		}
		time.Sleep(10 * time.Millisecond)
	}

	fwd := newPeerAudioForwarder("c-sent", func(string) *Bridge { return br })
	for range n {
		fwd.forward(make([]float32, 960))
	}
	for i := range n {
		select {
		case size := <-received:
			if size != 960*2 {
				t.Fatalf("frame %d: browser got %d bytes, want %d", i, size, 960*2)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("browser got %d of %d frames", i, n)
		}
	}
	fwd.logSummary(log)

	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("want only the summary line at Info, got %d:\n%s", len(lines), logs.String())
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatal(err)
	}
	if rec["msg"] != "call bridge summary" || rec["level"] != "INFO" || rec["call_id"] != "c-sent" {
		t.Fatalf("unexpected line: %v", rec)
	}
	want := map[string]float64{
		"bridge_sent": n, "bridge_no_bridge": 0, "bridge_no_channel": 0, "bridge_send_errors": 0,
	}
	for f, exp := range want {
		if v, ok := rec[f]; !ok || v != exp {
			t.Errorf("%s = %v, want %v", f, v, exp)
		}
	}
}
