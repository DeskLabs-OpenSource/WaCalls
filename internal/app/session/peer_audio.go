package session

import (
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
)

// peerAudioForwarder hands the caller's decoded PCM of one call to its browser
// bridge and counts, per call, where each frame went: sent, no bridge for the
// call, no open data channel, or a failed send. Counting only: it never logs per
// frame. The counts go out once, in the "call bridge summary" line, when the
// call ends.
type peerAudioForwarder struct {
	callID    string
	getBridge func(callID string) *Bridge

	sent       atomic.Int64
	noBridge   atomic.Int64
	noChannel  atomic.Int64
	sendErrors atomic.Int64

	summaryOnce sync.Once
}

func newPeerAudioForwarder(callID string, getBridge func(callID string) *Bridge) *peerAudioForwarder {
	return &peerAudioForwarder{callID: callID, getBridge: getBridge}
}

func (f *peerAudioForwarder) forward(pcm []float32) {
	b := f.getBridge(f.callID)
	if b == nil {
		f.noBridge.Add(1)
		return
	}
	switch err := b.WritePCM(pcm); {
	case err == nil:
		f.sent.Add(1)
	case errors.Is(err, errNoChannel):
		f.noChannel.Add(1)
	default:
		f.sendErrors.Add(1)
	}
}

// logSummary writes the "call bridge summary" line, every field always, once per
// call: the call can end through more than one callback.
func (f *peerAudioForwarder) logSummary(log *slog.Logger) {
	f.summaryOnce.Do(func() {
		log.Info("call bridge summary",
			"call_id", f.callID,
			"bridge_sent", f.sent.Load(),
			"bridge_no_bridge", f.noBridge.Load(),
			"bridge_no_channel", f.noChannel.Load(),
			"bridge_send_errors", f.sendErrors.Load(),
		)
	})
}
