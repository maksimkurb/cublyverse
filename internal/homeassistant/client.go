// Package homeassistant is a small client of the Home Assistant REST API: it
// lists the phones that run the companion app and pushes an alarm to one, and
// announces on voice satellites.
package homeassistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Phone platforms; the alarm payload differs between them.
const (
	PlatformAndroid = "android"
	PlatformIOS     = "ios"
)

// servicePrefix marks the notify services of the companion app.
const servicePrefix = "mobile_app_"

// Client talks to one Home Assistant instance with a long-lived access token.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// New returns a client, or nil when the URL or the token is empty.
func New(baseURL, token string) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" || strings.TrimSpace(token) == "" {
		return nil
	}
	return &Client{baseURL: baseURL, token: strings.TrimSpace(token), http: &http.Client{Timeout: 15 * time.Second}}
}

// Phone is one companion app as Home Assistant names it.
type Phone struct {
	// Service is the notify service name, for example "mobile_app_pixel_8".
	Service string
	// Name is the human name of the device.
	Name string
}

// Phones lists the devices that accept notifications, sorted by name.
func (c *Client) Phones(ctx context.Context) ([]Phone, error) {
	var domains []struct {
		Domain   string `json:"domain"`
		Services map[string]struct {
			Name string `json:"name"`
		} `json:"services"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/services", nil, &domains); err != nil {
		return nil, err
	}
	out := []Phone{}
	for _, d := range domains {
		if d.Domain != "notify" {
			continue
		}
		for service, info := range d.Services {
			if !strings.HasPrefix(service, servicePrefix) {
				continue
			}
			name := strings.TrimPrefix(info.Name, "Send a notification via ")
			if name == "" || name == info.Name {
				name = strings.ReplaceAll(strings.TrimPrefix(service, servicePrefix), "_", " ")
			}
			out = append(out, Phone{Service: service, Name: name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// speakerPrefix marks the voice satellites.
const speakerPrefix = "assist_satellite."

// Speaker is a voice satellite that can announce a message.
type Speaker struct {
	EntityID string
	Name     string
}

// Speakers lists the voice satellites, sorted by name.
func (c *Client) Speakers(ctx context.Context) ([]Speaker, error) {
	var states []struct {
		EntityID   string `json:"entity_id"`
		Attributes struct {
			FriendlyName string `json:"friendly_name"`
		} `json:"attributes"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/states", nil, &states); err != nil {
		return nil, err
	}
	out := []Speaker{}
	for _, st := range states {
		if !strings.HasPrefix(st.EntityID, speakerPrefix) {
			continue
		}
		name := st.Attributes.FriendlyName
		if name == "" {
			name = strings.TrimPrefix(st.EntityID, speakerPrefix)
		}
		out = append(out, Speaker{EntityID: st.EntityID, Name: name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Announce speaks the message on the satellites.
func (c *Client) Announce(ctx context.Context, entityIDs []string, message string) error {
	return c.do(ctx, http.MethodPost, "/api/services/assist_satellite/announce",
		map[string]any{"entity_id": entityIDs, "message": message}, nil)
}

// StartTimer adds a named timer to a timer list and returns its id.
func (c *Client) StartTimer(ctx context.Context, list, name string, duration time.Duration) (string, error) {
	seconds := int(duration.Round(time.Second) / time.Second)
	var out struct {
		ServiceResponse map[string]struct {
			TimerID string `json:"timer_id"`
		} `json:"service_response"`
	}
	err := c.do(ctx, http.MethodPost, "/api/services/timer_list/create_timer?return_response", map[string]any{
		"entity_id": list, "name": name,
		"duration": fmt.Sprintf("%02d:%02d:%02d", seconds/3600, seconds%3600/60, seconds%60),
	}, &out)
	if err != nil {
		return "", err
	}
	id := out.ServiceResponse[list].TimerID
	if id == "" {
		return "", fmt.Errorf("homeassistant: %s did not create a timer", list)
	}
	return id, nil
}

// StopTimer cancels the timer and removes it from the list.
func (c *Client) StopTimer(ctx context.Context, list, timerID string) error {
	payload := map[string]any{"entity_id": list, "timer_id": timerID}
	// A finished timer cannot be cancelled, only removed.
	cancelErr := c.do(ctx, http.MethodPost, "/api/services/timer_list/cancel_timer", payload, nil)
	if err := c.do(ctx, http.MethodPost, "/api/services/timer_list/remove_timer", payload, nil); err != nil {
		return errors.Join(cancelErr, err)
	}
	return nil
}

// StopPlayer stops a media player.
func (c *Client) StopPlayer(ctx context.Context, entityID string) error {
	return c.do(ctx, http.MethodPost, "/api/services/media_player/media_stop", map[string]any{"entity_id": entityID}, nil)
}

// ClearAlarm removes the notification with the tag from the phone.
func (c *Client) ClearAlarm(ctx context.Context, service, tag string) error {
	if err := checkPhoneService(service); err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, "/api/services/notify/"+service,
		map[string]any{"message": "clear_notification", "data": map[string]any{"tag": tag}}, nil)
}

func checkPhoneService(service string) error {
	if !strings.HasPrefix(service, servicePrefix) || strings.ContainsAny(service, "/?#.") {
		return fmt.Errorf("homeassistant: %q is not a phone notify service", service)
	}
	return nil
}

// CancelledTimers returns the ids of the cancelled timers of a timer list.
func (c *Client) CancelledTimers(ctx context.Context, list string) ([]string, error) {
	var out struct {
		ServiceResponse map[string]struct {
			Timers []struct {
				TimerID string `json:"timer_id"`
				Status  string `json:"status"`
			} `json:"timers"`
		} `json:"service_response"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/services/timer_list/get_timers?return_response",
		map[string]any{"entity_id": list, "status": []string{"cancelled"}}, &out); err != nil {
		return nil, err
	}
	ids := []string{}
	for _, t := range out.ServiceResponse[list].Timers {
		if t.Status == "cancelled" {
			ids = append(ids, t.TimerID)
		}
	}
	return ids, nil
}

// Alarm is what rings on the phone.
type Alarm struct {
	Title string
	// Text is shown in the notification and, on Android, spoken aloud.
	Text string
	// Tag replaces an earlier notification with the same tag.
	Tag string
}

// Ring pushes a loud notification that sounds even when the phone is silent:
// the alarm stream and spoken text on Android, a critical alert on iOS.
func (c *Client) Ring(ctx context.Context, service, platform string, a Alarm) error {
	if err := checkPhoneService(service); err != nil {
		return err
	}
	for _, payload := range alarmPayloads(platform, a) {
		if err := c.do(ctx, http.MethodPost, "/api/services/notify/"+service, payload, nil); err != nil {
			return err
		}
	}
	return nil
}

func alarmPayloads(platform string, a Alarm) []map[string]any {
	if platform == PlatformIOS {
		return []map[string]any{{
			"title": a.Title, "message": a.Text,
			"data": map[string]any{
				"tag":  a.Tag,
				"push": map[string]any{"sound": map[string]any{"name": "default", "critical": 1, "volume": 1.0}},
			},
		}}
	}
	return []map[string]any{
		{
			"title": a.Title, "message": a.Text,
			"data": map[string]any{"tag": a.Tag, "ttl": 0, "priority": "high", "channel": "alarm_stream"},
		},
		{
			"message": "TTS",
			"data":    map[string]any{"tts_text": a.Title + ". " + a.Text, "ttl": 0, "priority": "high", "media_stream": "alarm_stream"},
		},
	}
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("homeassistant: encode request: %w", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return fmt.Errorf("homeassistant: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("homeassistant: %s %s: %w", method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("homeassistant: %s %s: status %d", method, path, res.StatusCode)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out); err != nil {
		return fmt.Errorf("homeassistant: decode response: %w", err)
	}
	return nil
}
