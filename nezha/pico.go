package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Local PicoClaw gateway bridge. The gateway listens on loopback only and
// authenticates with a local bearer token stored in a private JSON file.
type picoBridgeConfig struct {
	URL            string `json:"url"`
	Token          string `json:"token"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

type picoClient struct {
	cfg picoBridgeConfig
	mu  sync.Mutex
}

type picoMessage struct {
	Type      string         `json:"type"`
	ID        string         `json:"id,omitempty"`
	SessionID string         `json:"session_id,omitempty"`
	Payload   map[string]any `json:"payload,omitempty"`
}

func loadPicoConfig(path string) (*picoClient, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg picoBridgeConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("decode pico config: %w", err)
	}
	if !strings.HasPrefix(cfg.URL, "ws://127.0.0.1:") || cfg.Token == "" {
		return nil, fmt.Errorf("pico config requires loopback ws URL and token")
	}
	if cfg.TimeoutSeconds <= 0 || cfg.TimeoutSeconds > 180 {
		cfg.TimeoutSeconds = 90
	}
	return &picoClient{cfg: cfg}, nil
}

// Ask sends one user message to PicoClaw and returns the final assistant text.
// The gateway is configured without streaming; typing.stop marks completion.
// A short idle fallback covers gateways that do not send typing events.
func (p *picoClient) Ask(parent context.Context, text string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	ctx, cancel := context.WithTimeout(parent, time.Duration(p.cfg.TimeoutSeconds)*time.Second)
	defer cancel()

	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+p.cfg.Token)
	ws, _, err := websocket.Dial(ctx, p.cfg.URL, &websocket.DialOptions{HTTPHeader: headers})
	if err != nil {
		return "", fmt.Errorf("pico dial: %w", err)
	}
	defer ws.CloseNow()

	request := map[string]any{
		"type":    "message.send",
		"id":      fmt.Sprintf("nezha-%d", time.Now().UnixNano()),
		"payload": map[string]string{"content": text},
	}
	if err := wsjson.Write(ctx, ws, request); err != nil {
		return "", fmt.Errorf("pico send: %w", err)
	}

	type result struct {
		msg picoMessage
		err error
	}
	msgs := make(chan result, 8)
	go func() {
		for {
			var m picoMessage
			if err := wsjson.Read(ctx, ws, &m); err != nil {
				select {
				case msgs <- result{err: err}:
				case <-ctx.Done():
				}
				return
			}
			select {
			case msgs <- result{msg: m}:
			case <-ctx.Done():
				return
			}
		}
	}()

	var answer string
	var idle *time.Timer
	var idleC <-chan time.Time
	defer func() {
		if idle != nil {
			idle.Stop()
		}
	}()
	resetIdle := func() {
		if idle == nil {
			idle = time.NewTimer(700 * time.Millisecond)
			idleC = idle.C
		} else {
			if !idle.Stop() {
				select {
				case <-idle.C:
				default:
				}
			}
			idle.Reset(700 * time.Millisecond)
		}
	}
	for {
		select {
		case <-ctx.Done():
			if answer != "" {
				return answer, nil
			}
			return "", ctx.Err()
		case <-idleC:
			if answer != "" {
				return answer, nil
			}
		case r := <-msgs:
			if r.err != nil {
				if answer != "" {
					return answer, nil
				}
				return "", fmt.Errorf("pico read: %w", r.err)
			}
			m := r.msg
			switch m.Type {
			case "error":
				return "", fmt.Errorf("pico gateway error: %v", m.Payload["message"])
			case "typing.stop":
				if answer != "" {
					return answer, nil
				}
			case "message.create", "message.update":
				kind, _ := m.Payload["kind"].(string)
				if strings.EqualFold(kind, "thought") || strings.EqualFold(kind, "tool_calls") {
					continue
				}
				if thought, _ := m.Payload["thought"].(bool); thought {
					continue
				}
				if placeholder, _ := m.Payload["placeholder"].(bool); placeholder {
					continue
				}
				content, _ := m.Payload["content"].(string)
				if strings.TrimSpace(content) == "" {
					continue
				}
				answer = content
				resetIdle()
			}
		}
	}
}

// Clean speech text for the firmware TTS path and keep it under the client's
// byte limit. Markdown decoration is not useful when read aloud.
func cleanSpeech(s string) string {
	replacer := strings.NewReplacer("**", "", "__", "", "```", "", "`", "", "#", "")
	s = replacer.Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > 900 {
		s = string(runes[:900]) + "。"
	}
	return s
}
