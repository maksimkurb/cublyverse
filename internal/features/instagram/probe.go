package instagram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"
)

const probeTimeout = 20 * time.Second

// videoInfo is what Telegram needs to know about an uploaded video.
type videoInfo struct {
	Width, Height int
	Duration      time.Duration
	HasAudio      bool
}

// prober reads a downloaded file with ffprobe.
type prober struct {
	// Path is the ffprobe executable.
	Path string
}

// Probe reads one local MP4. The demuxer and protocols are pinned, so a crafted
// file cannot make ffprobe open anything else.
func (p prober) Probe(ctx context.Context, path string) (videoInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.Path, "-v", "error", "-protocol_whitelist", "file", "-f", "mov",
		"-print_format", "json", "-show_streams", "-show_format", path)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.Output()
	if err != nil {
		return videoInfo{}, fmt.Errorf("ffprobe: %w", err)
	}
	var result struct {
		Streams []struct {
			Type   string `json:"codec_type"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		return videoInfo{}, fmt.Errorf("ffprobe output: %w", err)
	}
	var info videoInfo
	for _, stream := range result.Streams {
		switch stream.Type {
		case "video":
			if info.Width == 0 {
				info.Width, info.Height = stream.Width, stream.Height
			}
		case "audio":
			info.HasAudio = true
		}
	}
	if info.Width == 0 || info.Height == 0 {
		return videoInfo{}, errors.New("ffprobe: no video stream")
	}
	if seconds, err := strconv.ParseFloat(result.Format.Duration, 64); err == nil && seconds > 0 {
		info.Duration = time.Duration(seconds * float64(time.Second))
	}
	return info, nil
}
