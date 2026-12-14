package food

// Silence segmentation of the streamed PCM (DESIGN §7, streaming voice v2):
// the cluster STT (wyoming-gigaam) buffers all audio until audio-stop and
// never emits partials during speech, so live words require splitting the
// PCM stream by silence into utterances. Each utterance is later sent over
// its own Wyoming connection; the segmenter here is the pure state machine
// that decides the boundaries (frames in, segment ranges out) and is unit
// tested with synthetic PCM.

import (
	"encoding/binary"
	"math"
)

// Segmentation parameters (DESIGN §7).
const (
	// VoiceFrameBytes is one 100 ms frame of PCM16 mono 16000 Hz audio
	// (1600 samples × 2 bytes).
	VoiceFrameBytes = 3200
	// voiceSpeechRMS is the energy-VAD threshold: a frame whose RMS level
	// reaches this fraction of full scale counts as speech.
	voiceSpeechRMS = 0.02
	// voiceHangoverFrames is the trailing silence that ends a segment:
	// 500 ms in 100 ms frames. The hangover silence is included in the
	// segment audio sent to the STT.
	voiceHangoverFrames = 5
	// voiceMinSpeechFrames is the least speech (300 ms) qualifying a
	// segment; shorter bursts (clicks, taps) are ignored.
	voiceMinSpeechFrames = 3
	// MaxSegmentSpeechFrames is the forced-segmentation cap: a segment is
	// finalised after this many speech frames (80 × 100 ms = 8 s of
	// speech) even without a silence pause, cut at the frame boundary.
	// Without it a continuous utterance with no ≥500 ms pause became one
	// huge segment whose longform inference could exceed the client
	// timeout and lose the whole transcript (prod 2026-12-14).
	MaxSegmentSpeechFrames = 80
)

// VoiceSegment is one utterance range in 100 ms frame indexes: frames
// [StartFrame, EndFrame) of the stream fed to a Segmenter.
type VoiceSegment struct {
	StartFrame int
	EndFrame   int
}

// SegmentAction is what one fed frame caused in the Segmenter.
type SegmentAction struct {
	// Started: this frame is the first speech frame of a new segment.
	Started bool
	// Qualified: this frame reached the minimum speech of the segment.
	Qualified bool
	// Ended: the hangover silence completed a qualified segment at this
	// frame (EndFrame includes the hangover frames), or the forced
	// segmentation cap (MaxSegmentSpeechFrames) cut it at this speech
	// frame boundary.
	Ended *VoiceSegment
	// Discarded: a burst below the minimum speech ended at this frame
	// (click noise); no segment is produced for it.
	Discarded bool
}

// Segmenter splits a PCM frame stream into utterances by energy VAD. Feed
// frames in stream order, then Flush at EOF. Not safe for concurrent use.
type Segmenter struct {
	nextFrame    int // index of the next frame to feed
	inSegment    bool
	start        int // first speech frame of the current segment
	speechFrames int
	silenceRun   int
}

// NewSegmenter returns a segmenter with the DESIGN §7 parameters.
func NewSegmenter() *Segmenter { return &Segmenter{} }

// FrameRMS returns the RMS level of one PCM16LE mono frame as a fraction of
// full scale (0 for empty or sub-sample frames).
func FrameRMS(frame []byte) float64 {
	n := len(frame) / 2
	if n == 0 {
		return 0
	}
	var sum float64
	for i := 0; i < n; i++ {
		v := float64(int16(binary.LittleEndian.Uint16(frame[i*2:]))) / 32768
		sum += v * v
	}
	return math.Sqrt(sum / float64(n))
}

// Feed consumes one frame (any chunk of PCM is accepted; the caller slices
// the stream into VoiceFrameBytes frames) and reports what it caused.
func (s *Segmenter) Feed(frame []byte) SegmentAction {
	idx := s.nextFrame
	s.nextFrame++
	if FrameRMS(frame) >= voiceSpeechRMS {
		var action SegmentAction
		if !s.inSegment {
			s.inSegment = true
			s.start = idx
			s.speechFrames = 0
			action.Started = true
		}
		s.speechFrames++
		s.silenceRun = 0
		if s.speechFrames == voiceMinSpeechFrames {
			action.Qualified = true
		}
		if s.speechFrames >= MaxSegmentSpeechFrames {
			ended := s.finish(idx + 1)
			ended.Started = action.Started
			ended.Qualified = action.Qualified
			return ended
		}
		return action
	}
	if !s.inSegment {
		return SegmentAction{}
	}
	s.silenceRun++
	if s.silenceRun < voiceHangoverFrames {
		return SegmentAction{}
	}
	action := s.finish(idx + 1)
	return action
}

// Flush ends the stream: a qualified trailing segment (including the
// silence fed so far, which is below the hangover) is returned, anything
// else yields nil.
func (s *Segmenter) Flush() *VoiceSegment {
	if !s.inSegment {
		return nil
	}
	return s.finish(s.nextFrame).Ended
}

// finish closes the current segment at the exclusive end frame, reporting
// it when qualified and discarding it otherwise (click noise).
func (s *Segmenter) finish(end int) SegmentAction {
	action := SegmentAction{}
	if s.speechFrames >= voiceMinSpeechFrames {
		action.Ended = &VoiceSegment{StartFrame: s.start, EndFrame: end}
	} else {
		action.Discarded = true
	}
	s.inSegment = false
	s.speechFrames = 0
	s.silenceRun = 0
	return action
}
