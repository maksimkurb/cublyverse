package instagram

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fakeFFprobe(t *testing.T, body string) prober {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ffprobe")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("write fake ffprobe: %v", err)
	}
	return prober{Path: path}
}

func TestProbe(t *testing.T) {
	p := fakeFFprobe(t, `echo '{"streams":[{"codec_type":"audio"},{"codec_type":"video","width":720,"height":1280}],"format":{"duration":"12.5"}}'`)
	got, err := p.Probe(context.Background(), "v.mp4")
	want := videoInfo{Width: 720, Height: 1280, Duration: 12500 * time.Millisecond, HasAudio: true}
	if err != nil || got != want {
		t.Fatalf("Probe = %+v, %v", got, err)
	}
	for name, body := range map[string]string{
		"no video": `echo '{"streams":[{"codec_type":"audio"}]}'`,
		"not json": `echo x`,
		"fails":    `exit 1`,
	} {
		if _, err := fakeFFprobe(t, body).Probe(context.Background(), "v.mp4"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
