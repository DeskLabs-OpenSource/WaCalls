package call

import (
	"sync/atomic"

	"wacalls/internal/voip/core"
)

// rtpInboundTally counts, per call, what happened to each RTP packet from the
// peer after the ssrc == selfSsrc test: which silent drop took it, or that it
// reached its payload handler. Every packet counts under at most one drop. It is
// reset in cleanupMedia together with srtpDrops and written in the
// "call quality summary". Counting only: nothing here logs per packet.
type rtpInboundTally struct {
	in               atomic.Int64
	dropDeclaredSelf atomic.Int64
	dropNoHandler    atomic.Int64
	dropNoSrtp       atomic.Int64
	dropEmpty        atomic.Int64
	accepted         atomic.Int64
	// unhandledPT holds the first payload type seen without a handler, plus one
	// (0 means none seen), so payload type 0 stays distinguishable.
	unhandledPT atomic.Int32
}

type rtpInboundCounts struct {
	In               int64
	DropDeclaredSelf int64
	DropNoHandler    int64
	DropNoSrtp       int64
	DropEmpty        int64
	Accepted         int64
	// UnhandledPT is the first payload type seen without a handler, or -1.
	UnhandledPT int
}

func (t *rtpInboundTally) noteUnhandled(pt uint8) {
	t.dropNoHandler.Add(1)
	t.unhandledPT.CompareAndSwap(0, int32(pt)+1)
}

func (t *rtpInboundTally) snapshotAndReset() rtpInboundCounts {
	return rtpInboundCounts{
		In:               t.in.Swap(0),
		DropDeclaredSelf: t.dropDeclaredSelf.Swap(0),
		DropNoHandler:    t.dropNoHandler.Swap(0),
		DropNoSrtp:       t.dropNoSrtp.Swap(0),
		DropEmpty:        t.dropEmpty.Swap(0),
		Accepted:         t.accepted.Swap(0),
		UnhandledPT:      int(t.unhandledPT.Swap(0)) - 1,
	}
}

// inboundSummaryArgs lists every inbound counter of the call, always, in a fixed
// order: a zero is the information (the chain stopped before that link).
func inboundSummaryArgs(r rtpInboundCounts, a core.InboundAudioStats) []any {
	return []any{
		"rtp_in", r.In,
		"rtp_drop_declared_self", r.DropDeclaredSelf,
		"rtp_drop_no_handler", r.DropNoHandler,
		"rtp_unhandled_pt", r.UnhandledPT,
		"rtp_drop_no_srtp", r.DropNoSrtp,
		"rtp_drop_empty", r.DropEmpty,
		"rtp_accepted", r.Accepted,
		"frames_decoded", a.FramesDecoded,
		"frames_opus", a.FramesOpus,
		"frames_silenced_inactive", a.FramesSilencedInactive,
		"frames_silenced_rate", a.FramesSilencedRate,
		"frames_silenced_duration", a.FramesSilencedDuration,
		"frames_silenced_low_rate", a.FramesSilencedLowRate,
		"frames_silenced_std_opus", a.FramesSilencedStdOpus,
		"frames_silenced_empty", a.FramesSilencedEmpty,
		"decode_errors", a.DecodeErrors,
		"decode_empty", a.DecodeEmpty,
		"frames_concealed", a.FramesConcealed,
		"pcm_out", a.PcmOut,
	}
}
