//go:build nativemlow

package nativemlow

import (
	"testing"

	"wacalls/internal/voip/codec/mlow"
	"wacalls/internal/voip/codec/opus"
	"wacalls/internal/voip/core"
)

// The native image decodes through the wrapper built here, the way the session
// builds it: Opus fallback around WrapEncoder around the pure-Go MLow codec. The
// end-of-call summary reads the frame tallies through that chain, so the wrapper
// must hand back the inner decoder's counts, not zeros.
func TestWrapEncoderPassesDecodeStatsThrough(t *testing.T) {
	inner, err := mlow.NewMLowCodec(mlow.DefaultCodecOptions)
	if err != nil {
		t.Fatalf("codec: %v", err)
	}
	wrapped, mode := WrapEncoder(inner)
	if mode != "native" {
		t.Fatalf("WrapEncoder mode = %q, want native", mode)
	}
	c := opus.WithFallback(wrapped)
	defer c.Close()

	src, ok := c.(core.DecodeStatsSource)
	if !ok {
		t.Fatalf("%T does not report DecodeStats", c)
	}

	// One active frame from the native encoder, decoded as audio.
	frame, err := c.Encode(tone(1))
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if _, err := c.Decode(frame); err != nil {
		t.Fatalf("Decode active: %v", err)
	}
	// One 32 kHz frame (TOC 0x70: active, 60 ms, 32 kHz), silenced for the rate.
	if _, err := c.Decode([]byte{0x70, 1, 2, 3, 4, 5, 6, 7}); err != nil {
		t.Fatalf("Decode 0x70: %v", err)
	}

	got := src.DecodeStats()
	want := core.DecodeStats{FramesDecoded: 1, FramesSilencedRate: 1}
	if got != want {
		t.Fatalf("DecodeStats = %+v, want %+v", got, want)
	}
}
