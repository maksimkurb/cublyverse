package food

import (
	"encoding/binary"
	"testing"
)

// speechFrame returns one 100 ms frame at the given constant amplitude
// (fraction of full scale); silenceFrame is digital zero.
func speechFrame(amplitude float64) []byte {
	frame := make([]byte, VoiceFrameBytes)
	v := uint16(int16(amplitude * 32767))
	for i := 0; i < len(frame); i += 2 {
		binary.LittleEndian.PutUint16(frame[i:], v)
	}
	return frame
}

func silenceFrame() []byte { return make([]byte, VoiceFrameBytes) }

func feedFrames(seg *Segmenter, frames [][]byte) []SegmentAction {
	var actions []SegmentAction
	for _, frame := range frames {
		actions = append(actions, seg.Feed(frame))
	}
	return actions
}

func repeat(frame []byte, n int) [][]byte {
	out := make([][]byte, n)
	for i := range out {
		out[i] = frame
	}
	return out
}

func concat(groups ...[][]byte) [][]byte {
	var out [][]byte
	for _, group := range groups {
		out = append(out, group...)
	}
	return out
}

// Two utterances with a silence gap produce two segments with exact frame
// ranges; the hangover silence belongs to the first segment, and leading
// silence is trimmed.
func TestSegmenterTwoUtterances(t *testing.T) {
	// 3 leading silence, 5 speech (frames 3..7), 10 silence (8..17: 7
	// hangover frames close segment 1 at frame 14, the remaining 3 are
	// leading silence of the gap), 4 speech (18..21), then EOF flush.
	frames := concat(
		repeat(silenceFrame(), 3),
		repeat(speechFrame(0.5), 5),
		repeat(silenceFrame(), 10),
		repeat(speechFrame(0.5), 4),
	)
	seg := NewSegmenter()
	var actions []SegmentAction
	for _, frame := range frames {
		actions = append(actions, seg.Feed(frame))
	}
	if !actions[3].Started {
		t.Errorf("action[3] = %+v, want Started at the first speech frame", actions[3])
	}
	if !actions[5].Qualified {
		t.Errorf("action[5] = %+v, want Qualified at the 3rd speech frame", actions[5])
	}
	ended := actions[14].Ended // last speech 7 + 7 hangover frames fed at 14
	if ended == nil || ended.StartFrame != 3 || ended.EndFrame != 15 {
		t.Fatalf("segment 1 = %+v, want [3,15) (speech 3..7 + hangover 8..14)", ended)
	}
	if actions[18].Ended != nil || !actions[18].Started {
		t.Errorf("action[18] = %+v, want Started of segment 2", actions[18])
	}
	trailing := seg.Flush()
	if trailing == nil || trailing.StartFrame != 18 || trailing.EndFrame != 22 {
		t.Fatalf("segment 2 = %+v, want [18,22)", trailing)
	}
}

// Leading and trailing silence are trimmed: a flushed segment ends at the
// last fed frame only because the hangover never completed; silence beyond
// the hangover is not part of any segment.
func TestSegmenterTrailingSilenceTrimmed(t *testing.T) {
	frames := concat(
		repeat(silenceFrame(), 2),
		repeat(speechFrame(0.5), 3), // frames 2..4
		repeat(silenceFrame(), 12),  // 5..16; hangover completes at 11
	)
	seg := NewSegmenter()
	actions := feedFrames(seg, frames)
	ended := actions[11].Ended
	if ended == nil || ended.StartFrame != 2 || ended.EndFrame != 12 {
		t.Fatalf("segment = %+v, want [2,12) (speech 2..4 + 7 hangover)", ended)
	}
	if actions[12].Started || actions[12].Ended != nil {
		t.Errorf("extra silence after hangover started something: %+v", actions[12])
	}
	if trailing := seg.Flush(); trailing != nil {
		t.Errorf("flush = %+v, want nil (no open segment)", trailing)
	}
}

// A click below the 300 ms minimum speech is discarded, not segmented, and
// the following real utterance starts cleanly after it.
func TestSegmenterClickIgnored(t *testing.T) {
	frames := concat(
		repeat(speechFrame(0.9), 2), // click: frames 0..1
		repeat(silenceFrame(), 7),   // hangover at frame 8 discards it
		repeat(speechFrame(0.5), 4), // real utterance: frames 9..12
	)
	seg := NewSegmenter()
	actions := feedFrames(seg, frames)
	if !actions[8].Discarded || actions[8].Ended != nil {
		t.Fatalf("action[8] = %+v, want Discarded for the click", actions[8])
	}
	if !actions[9].Started {
		t.Errorf("action[9] = %+v, want Started of the real utterance", actions[9])
	}
	trailing := seg.Flush()
	if trailing == nil || trailing.StartFrame != 9 || trailing.EndFrame != 13 {
		t.Fatalf("trailing = %+v, want [9,13)", trailing)
	}
}

// Quiet-but-real speech above the threshold qualifies; below-threshold
// hum never opens a segment.
func TestSegmenterThreshold(t *testing.T) {
	if rms := FrameRMS(speechFrame(0.5)); rms < 0.49 || rms > 0.51 {
		t.Errorf("FrameRMS(speech 0.5) = %v, want ~0.5", rms)
	}
	if rms := FrameRMS(silenceFrame()); rms != 0 {
		t.Errorf("FrameRMS(silence) = %v, want 0", rms)
	}
	seg := NewSegmenter()
	for i, action := range feedFrames(seg, repeat(speechFrame(0.01), 10)) {
		if action.Started {
			t.Fatalf("frame %d below threshold started a segment", i)
		}
	}
	if trailing := seg.Flush(); trailing != nil {
		t.Errorf("flush = %+v, want nil", trailing)
	}
	// Speech with short internal pauses stays one segment.
	seg = NewSegmenter()
	frames := concat(
		repeat(speechFrame(0.5), 3),
		repeat(silenceFrame(), 3), // < hangover: same segment
		repeat(speechFrame(0.5), 2),
	)
	actions := feedFrames(seg, frames)
	for i, action := range actions {
		if action.Ended != nil || action.Discarded {
			t.Fatalf("frame %d action = %+v, want no boundary inside one utterance", i, action)
		}
	}
	if trailing := seg.Flush(); trailing == nil || trailing.StartFrame != 0 || trailing.EndFrame != 8 {
		t.Fatalf("trailing = %+v, want [0,8)", trailing)
	}
}
