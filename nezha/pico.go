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

	askMu   sync.Mutex
	writeMu sync.Mutex
	mu      sync.Mutex
	conn    *websocket.Conn
	answer  chan picoMessage

	onProactive func(string)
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

// Run holds one persistent connection to the gateway for the production
// session. PicoClaw broadcasts both question answers and proactive cron
// messages on this session; while an Ask is waiting, messages are routed to
// that request, otherwise final assistant messages are delivered to onProactive.
func (p *picoClient) Run(ctx context.Context, onProactive func(string)) {
	p.onProactive = onProactive
	delay := time.Second
	for ctx.Err() == nil {
		headers := http.Header{}
		headers.Set("Authorization", "Bearer "+p.cfg.Token)
		ws, _, err := websocket.Dial(ctx, p.cfg.URL, &websocket.DialOptions{HTTPHeader: headers})
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			if delay < 15*time.Second {
				delay *= 2
			}
			continue
		}
		delay = time.Second
		p.mu.Lock()
		p.conn = ws
		p.mu.Unlock()
		for {
			var m picoMessage
			if err := wsjson.Read(ctx, ws, &m); err != nil {
				break
			}
			p.dispatch(m)
		}
		ws.CloseNow()
		p.mu.Lock()
		if p.conn == ws {
			p.conn = nil
		}
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func finalAssistantContent(m picoMessage) (string, bool) {
	if m.Type != "message.create" && m.Type != "message.update" {
		return "", false
	}
	kind, _ := m.Payload["kind"].(string)
	if strings.EqualFold(kind, "thought") || strings.EqualFold(kind, "tool_calls") {
		return "", false
	}
	if thought, _ := m.Payload["thought"].(bool); thought {
		return "", false
	}
	if placeholder, _ := m.Payload["placeholder"].(bool); placeholder {
		return "", false
	}
	content, _ := m.Payload["content"].(string)
	if strings.TrimSpace(content) == "" {
		return "", false
	}
	return content, true
}

func (p *picoClient) dispatch(m picoMessage) {
	p.mu.Lock()
	answer := p.answer
	p.mu.Unlock()
	if answer != nil {
		select {
		case answer <- m:
		default:
		}
		return
	}
	if content, ok := finalAssistantContent(m); ok && p.onProactive != nil {
		go p.onProactive(content)
	}
}

// Ask sends one user message to PicoClaw and returns the final assistant text.
// The gateway is configured without streaming; typing.stop marks completion.
// A short idle fallback covers gateways that do not send typing events.
func (p *picoClient) Ask(parent context.Context, text string) (string, error) {
	p.askMu.Lock()
	defer p.askMu.Unlock()

	ctx, cancel := context.WithTimeout(parent, time.Duration(p.cfg.TimeoutSeconds)*time.Second)
	defer cancel()

	p.mu.Lock()
	ws := p.conn
	answer := make(chan picoMessage, 32)
	if ws != nil {
		p.answer = answer
	}
	p.mu.Unlock()
	if ws == nil {
		return "", fmt.Errorf("pico gateway not connected")
	}
	defer func() {
		p.mu.Lock()
		if p.answer == answer {
			p.answer = nil
		}
		p.mu.Unlock()
	}()

	request := map[string]any{
		"type":    "message.send",
		"id":      fmt.Sprintf("nezha-%d", time.Now().UnixNano()),
		"payload": map[string]string{"content": text},
	}
	p.writeMu.Lock()
	err := wsjson.Write(ctx, ws, request)
	p.writeMu.Unlock()
	if err != nil {
		return "", fmt.Errorf("pico send: %w", err)
	}

	var reply string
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
			if reply != "" {
				return reply, nil
			}
			return "", ctx.Err()
		case <-idleC:
			if reply != "" {
				return reply, nil
			}
		case m := <-answer:
			switch m.Type {
			case "error":
				return "", fmt.Errorf("pico gateway error: %v", m.Payload["message"])
			case "typing.stop":
				if reply != "" {
					return reply, nil
				}
			default:
				if content, ok := finalAssistantContent(m); ok {
					reply = content
					resetIdle()
				}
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
