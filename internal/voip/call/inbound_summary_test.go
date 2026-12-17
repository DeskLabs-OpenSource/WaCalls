package call

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"math"
	"strings"
	"sync"
	"testing"

	"wacalls/internal/voip/codec/mlow"
	"wacalls/internal/voip/codec/opus"
	"wacalls/internal/voip/core"
	"wacalls/internal/voip/engine"
	"wacalls/internal/voip/extension/audio"
	"wacalls/internal/voip/media"
)

// syncBuffer is a log sink safe for the audio send loop's goroutine.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// inboundCounterFields is every inbound counter the "call quality summary" must
// carry, always, even at zero.
var inboundCounterFields = []string{
	"rtp_in", "rtp_drop_declared_self", "rtp_drop_no_handler", "rtp_unhandled_pt",
	"rtp_drop_no_srtp", "rtp_drop_empty", "rtp_accepted",
	"frames_decoded", "frames_opus",
	"frames_silenced_inactive", "frames_silenced_rate", "frames_silenced_duration",
	"frames_silenced_low_rate", "frames_silenced_std_opus", "frames_silenced_empty",
	"decode_errors", "decode_empty", "frames_concealed", "pcm_out",
}

// summaryRig is a receiving CallManager wired like production (MLow behind the
// Opus fallback, inside the audio extension), with SRTP keyed and receiver stats
// ready, plus a sender whose packets go straight into the receiver.
type summaryRig struct {
	recv *CallManager
	send *CallManager
	logs *syncBuffer
}

func newSummaryRig(t *testing.T, sendPT uint8) *summaryRig {
	t.Helper()
	k1, k2 := km(1), km(9)
	logs := &syncBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo}))

	codec, err := mlow.NewMLowCodec(mlow.DefaultCodecOptions)
	if err != nil {
		t.Fatalf("codec: %v", err)
	}
	recv := NewCallManager(fakeSock{}, log, audio.New(opus.WithFallback(codec)))
	recv.relay = &fakeRelay{}
	recv.srtp = engine.NewSrtpManager(k2, k1, core.SRTPRecvAuthTagLen, core.SRTPSendAuthTagLen)
	recv.recvStats = media.NewRTCPReceiverStats()
	recv.selfSsrc = 2000
	recv.currentCall = NewIncomingCall("c-summary", "peer@lid", "creator@lid", "", core.CallMediaTypeAudio)
	recv.OnPeerAudio = func([]float32) {}
	recv.ensureExtensionsAttachedLocked("our.0", "peer.0")

	send := NewCallManager(fakeSock{}, slog.Default())
	send.relay = &fakeRelay{onData: recv.onRelayData}
	send.srtp = engine.NewSrtpManager(k1, k2, core.SRTPSendAuthTagLen, core.SRTPRecvAuthTagLen)
	send.rtpSession = media.NewRtpSession(1000, sendPT, 16000, 960)
	send.selfSsrc = 1000
	return &summaryRig{recv: recv, send: send, logs: logs}
}

func (r *summaryRig) sendFrames(t *testing.T, n int, payload []byte) {
	t.Helper()
	for range n {
		if err := r.send.sendAudioFrame(payload, 960); err != nil {
			t.Fatalf("sendAudioFrame: %v", err)
		}
	}
}

// endAndReadSummary ends the call's media and returns the single
// "call quality summary" line as a map.
func (r *summaryRig) endAndReadSummary(t *testing.T) map[string]any {
	t.Helper()
	r.recv.cleanupMedia()
	var found []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(r.logs.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line is not JSON: %q", line)
		}
		if rec["msg"] == "call quality summary" {
			found = append(found, rec)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want exactly 1 call quality summary line, got %d; logs:\n%s", len(found), r.logs.String())
	}
	if lvl := found[0]["level"]; lvl != "INFO" {
		t.Fatalf("summary level = %v, want INFO", lvl)
	}
	return found[0]
}

// assertCounters checks every inbound counter field is present and equals want
// (fields absent from want must be 0, except rtp_unhandled_pt which defaults to -1).
func assertCounters(t *testing.T, got map[string]any, want map[string]float64) {
	t.Helper()
	for _, f := range inboundCounterFields {
		v, ok := got[f]
		if !ok {
			t.Errorf("field %s missing from the summary", f)
			continue
		}
		exp, set := want[f]
		if !set {
			exp = 0
			if f == "rtp_unhandled_pt" {
				exp = -1
			}
		}
		if n, isNum := v.(float64); !isNum || n != exp {
			t.Errorf("%s = %v, want %v", f, v, exp)
		}
	}
}

// Link 1: RTP with a payload type nothing handles is dropped before SRTP. The
// summary must say how many, which type, and that loss stayed 0.
func TestQualitySummaryCountsUnhandledPayloadType(t *testing.T) {
	const n = 5
	const pt = 111
	rig := newSummaryRig(t, pt)
	rig.sendFrames(t, n, []byte{0x50, 1, 2, 3, 4, 5, 6, 7})
	got := rig.endAndReadSummary(t)
	assertCounters(t, got, map[string]float64{
		"rtp_in": n, "rtp_drop_no_handler": n, "rtp_unhandled_pt": pt,
	})
	if got["loss"] != float64(0) {
		t.Errorf("loss = %v, want 0", got["loss"])
	}
}

// Link 2: frames with a 32 kHz TOC (0x70: active, 60 ms, 32 kHz) reach the
// decoder and become silence for the rate reason only.
func TestQualitySummaryCountsRateSilencedFrames(t *testing.T) {
	const n = 4
	rig := newSummaryRig(t, core.PayloadTypeWhatsAppOpus)
	rig.sendFrames(t, n, []byte{0x70, 1, 2, 3, 4, 5, 6, 7})
	got := rig.endAndReadSummary(t)
	assertCounters(t, got, map[string]float64{
		"rtp_in": n, "rtp_accepted": n, "frames_silenced_rate": n, "pcm_out": n,
	})
}

// Link 3: inactive frames (TOC 0x90, a SID/CN frame) become silence for the
// inactive reason only.
func TestQualitySummaryCountsInactiveSilencedFrames(t *testing.T) {
	const n = 3
	rig := newSummaryRig(t, core.PayloadTypeWhatsAppOpus)
	rig.sendFrames(t, n, []byte{0x90, 1, 2, 3})
	got := rig.endAndReadSummary(t)
	assertCounters(t, got, map[string]float64{
		"rtp_in": n, "rtp_accepted": n, "frames_silenced_inactive": n, "pcm_out": n,
	})
}

// Link 0: a call where no RTP ever arrived still writes the line, with every
// counter present at zero.
func TestQualitySummaryWithoutRTPWritesEveryFieldAtZero(t *testing.T) {
	rig := newSummaryRig(t, core.PayloadTypeWhatsAppOpus)
	got := rig.endAndReadSummary(t)
	assertCounters(t, got, nil)
}

// activeFrames encodes n 60 ms frames of a tone with the pure-Go MLow encoder:
// active 16 kHz frames, the ones the decoder turns into audio.
func activeFrames(t *testing.T, n int) [][]byte {
	t.Helper()
	enc, err := mlow.NewMLowCodec(mlow.DefaultCodecOptions)
	if err != nil {
		t.Fatalf("codec: %v", err)
	}
	defer enc.Close()
	pcm := make([]float32, 960)
	frames := make([][]byte, 0, n)
	for f := range n {
		for i := range pcm {
			pcm[i] = float32(0.5 * math.Sin(2*math.Pi*440*float64(f*960+i)/16000))
		}
		frame, err := enc.Encode(pcm)
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		frames = append(frames, frame)
	}
	return frames
}

// The healthy chain: active frames are decoded as audio and leave the extension
// as PCM, every frame, with no silence reason counted.
func TestQualitySummaryCountsDecodedActiveFrames(t *testing.T) {
	const n = 5
	rig := newSummaryRig(t, core.PayloadTypeWhatsAppOpus)
	for _, frame := range activeFrames(t, n) {
		rig.sendFrames(t, 1, frame)
	}
	got := rig.endAndReadSummary(t)
	assertCounters(t, got, map[string]float64{
		"rtp_in": n, "rtp_accepted": n, "frames_decoded": n, "pcm_out": n,
	})
}

// No log per frame or per packet: a call writes the same number of lines at
// Info and above whether it carried 2 or 60 rounds of frames. The default slog
// logger goes to the same sink, as cmd/server does, so a log anywhere in the
// chain shows up here.
func TestCallInfoLinesDoNotGrowWithFrames(t *testing.T) {
	infoLines := func(rounds int) int {
		rig := newSummaryRig(t, core.PayloadTypeWhatsAppOpus)
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(rig.logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
		defer slog.SetDefault(prev)

		active := activeFrames(t, rounds)
		for r := range rounds {
			rig.sendFrames(t, 1, active[r])                         // decoded
			rig.sendFrames(t, 1, []byte{0x70, 1, 2, 3, 4, 5, 6, 7}) // silenced: rate
			rig.sendFrames(t, 1, []byte{0x90, 1, 2, 3})             // silenced: inactive
		}
		got := rig.endAndReadSummary(t)
		assertCounters(t, got, map[string]float64{
			"rtp_in": 3 * float64(rounds), "rtp_accepted": 3 * float64(rounds),
			"frames_decoded": float64(rounds), "frames_silenced_rate": float64(rounds),
			"frames_silenced_inactive": float64(rounds), "pcm_out": 3 * float64(rounds),
		})
		return len(strings.Split(strings.TrimSpace(rig.logs.String()), "\n"))
	}
	few, many := infoLines(2), infoLines(60)
	if few != many {
		t.Fatalf("Info lines grow with the frames: %d lines for 2 rounds, %d for 60", few, many)
	}
}
