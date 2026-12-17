package mlow

import "wacalls/internal/voip/core"

type mlowCodec struct {
	enc *MlowEncoder
	dec *MlowDecoder
}

func NewMLowCodec(opts CodecOptions) (core.AudioCodec, error) {
	_ = opts
	return &mlowCodec{
		enc: NewMlowEncoder(),
		dec: NewMlowDecoder(),
	}, nil
}

func (c *mlowCodec) Encode(pcm []float32) ([]byte, error) {
	if len(pcm) == 0 {
		return nil, nil
	}
	return c.enc.Encode(pcm)
}

func (c *mlowCodec) Decode(frame []byte) ([]float32, error) {
	return c.dec.Decode(frame), nil
}

// DecodeStats reports the decoder's frame tallies. FramesOpus stays 0 here: the
// Opus fallback wrapper counts those.
func (c *mlowCodec) DecodeStats() core.DecodeStats {
	st := c.dec.SilenceStats()
	return core.DecodeStats{
		FramesDecoded:          st.Decoded,
		FramesSilencedInactive: st.SilencedInactive,
		FramesSilencedRate:     st.SilencedRate,
		FramesSilencedDuration: st.SilencedDuration,
		FramesSilencedLowRate:  st.SilencedLowRate,
		FramesSilencedStdOpus:  st.SilencedStdOpus,
		FramesSilencedEmpty:    st.SilencedEmpty,
	}
}

func (c *mlowCodec) FrameSize() int  { return mlowFrameSize }
func (c *mlowCodec) SampleRate() int { return mlowSampleRate }
func (c *mlowCodec) Close()          {}
