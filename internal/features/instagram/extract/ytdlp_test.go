package extract

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fakeYTDLP writes an executable that records its arguments and environment
// and then runs body.
func fakeYTDLP(t *testing.T, body string) (*YTDLP, string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + dir + "/args'\nenv > '" + dir + "/env'\n" + body + "\n"
	path := filepath.Join(dir, "yt-dlp")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake yt-dlp: %v", err)
	}
	return &YTDLP{Path: path}, dir
}

func testdata(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestYTDLPPosts(t *testing.T) {
	cdn := "https://v.cdn.fbcdn.net/"
	tests := []struct {
		file string
		want Post
		err  error
	}{
		{file: "reel.json", want: Post{Author: "invented.author", Items: []Item{{VideoURLs: []string{cdn + "best.mp4", cdn + "low.mp4"}}}}},
		{file: "reel_noaudio.json", want: Post{Author: "invented.author", Items: []Item{{VideoURLs: []string{cdn + "silent.mp4"}, NoAudio: true}}}},
		{file: "carousel.json", want: Post{Author: "invented.author", Items: []Item{
			{}, {VideoURLs: []string{cdn + "two.mp4"}}, {}, {VideoURLs: []string{cdn + "four.mp4"}},
		}}},
		{file: "photo.json", want: Post{Author: "invented.author", Items: []Item{{}}}},
		{file: "dash_only.json", err: ErrBroken},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			y, _ := fakeYTDLP(t, "cat '"+testdata(t, tt.file)+"'")
			got, err := y.Extract(context.Background(), "AAAAAAA")
			if !errors.Is(err, tt.err) || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Extract = %+v, %v; want %+v, %v", got, err, tt.want, tt.err)
			}
		})
	}
}

func TestYTDLPCommand(t *testing.T) {
	t.Setenv("TELEGRAM_BOT_TOKEN", "secret")
	t.Setenv("DATABASE_URL", "postgres://secret")
	y, dir := fakeYTDLP(t, "cat '"+testdata(t, "photo.json")+"'")
	if _, err := y.Extract(context.Background(), "AAAAAAA"); err != nil {
		t.Fatalf("Extract: %v", err)
	}
	args, err := os.ReadFile(filepath.Join(dir, "args"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"--ignore-config", "--no-plugin-dirs", "--no-cache-dir", "--use-extractors", "Instagram", "--force-ipv4",
		"--socket-timeout", "15", "--no-warnings", "--no-progress", "--ignore-no-formats-error", "-J",
		"https://www.instagram.com/p/AAAAAAA/",
	}
	if got := strings.Fields(string(args)); !reflect.DeepEqual(got, want) {
		t.Fatalf("args = %q", got)
	}
	env, err := os.ReadFile(filepath.Join(dir, "env"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(env), "secret") {
		t.Fatalf("the process sees secrets: %s", env)
	}
	home := ""
	for _, line := range strings.Split(string(env), "\n") {
		if value, ok := strings.CutPrefix(line, "HOME="); ok {
			home = value
		}
	}
	if _, err := os.Stat(home); home == "" || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary home %q is not removed: %v", home, err)
	}
}

func TestYTDLPErrors(t *testing.T) {
	tests := []struct {
		stderr string
		want   error
	}{
		{"ERROR: you have exceeded the rate-limit", ErrRateLimited},
		{"ERROR: HTTP Error 429: Too Many Requests", ErrRateLimited},
		{"ERROR: Instagram sent an empty media response", ErrUnavailable},
		{"ERROR: You need to log in to access this content", ErrUnavailable},
		{"ERROR: This content is only available for registered users", ErrUnavailable},
		{"ERROR: Restricted Video", ErrRestricted},
		{"ERROR: [Instagram] X: This content is not for all: It can only be seen by certain audiences.", ErrRestricted},
		{"ERROR: something else at https://v.cdn.fbcdn.net/secret?token=1", ErrBroken},
	}
	for _, tt := range tests {
		t.Run(tt.stderr, func(t *testing.T) {
			y, _ := fakeYTDLP(t, "echo '"+tt.stderr+"' >&2\nexit 1")
			_, err := y.Extract(context.Background(), "AAAAAAA")
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if strings.Contains(err.Error(), "fbcdn") {
				t.Fatalf("the error carries an address: %v", err)
			}
		})
	}
}

func TestYTDLPBadOutput(t *testing.T) {
	for name, body := range map[string]string{
		"not json": "echo oops",
		"too big":  "head -c 6000000 /dev/zero",
		"missing":  "exit 2",
	} {
		t.Run(name, func(t *testing.T) {
			y, _ := fakeYTDLP(t, body)
			if _, err := y.Extract(context.Background(), "AAAAAAA"); !errors.Is(err, ErrBroken) {
				t.Fatalf("err = %v, want ErrBroken", err)
			}
		})
	}
}

func TestYTDLPTimeoutAndCancel(t *testing.T) {
	y, _ := fakeYTDLP(t, "exec sleep 30")
	y.Timeout = 50 * time.Millisecond
	if _, err := y.Extract(context.Background(), "AAAAAAA"); !errors.Is(err, ErrBroken) {
		t.Fatalf("timeout err = %v, want ErrBroken", err)
	}
	y.Timeout = 0
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := y.Extract(ctx, "AAAAAAA"); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrBroken) {
		t.Fatalf("cancel err = %v", err)
	}
}
