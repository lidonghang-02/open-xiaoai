package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/cxjava/open-xiaoai/apps/client/services/monitor"
)

// Local-only overrides for verified firmware layouts. Never accept a path
// from a WebSocket event, a recognizer payload or a remote RPC.
type nativePaths struct {
	Log string `json:"instruction_log"`
	TTS string `json:"tts_helper"`
}

var native = nativePaths{monitor.InstructionFilePath, "/usr/sbin/tts_play.sh"}

// OH2P 1.62.41 interpolates its argument inside a JSON string and its
// EXIT trap exits 0 even on miplayer failure. Scope this ABI to exact bytes.
const stockHelperSHA = "7d6b186ba819321ebd81c7215f816420740f291e7b69e6bd84761093fd77f48c"

func stockHelper(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, 10047))
	return err == nil && n == 10046 && fmt.Sprintf("%x", h.Sum(nil)) == stockHelperSHA
}

func stockArgument(text string) string {
	raw, _ := json.Marshal(text)
	arg := string(raw[1 : len(raw)-1])
	if strings.HasPrefix(arg, "-") {
		arg = `\u002d` + arg[1:]
	}
	return arg
}

// Inspect only complete log lines; do not forward the helper's text to logs.
type stockReceipt struct {
	line []byte
	long bool
	ok   bool
}

func (r *stockReceipt) Write(b []byte) (int, error) {
	for _, c := range b {
		if c == '\n' {
			if !r.long {
				_, message, found := strings.Cut(string(r.line), "] - Script finished with exit code: ")
				if found {
					r.ok = message == "0"
				}
			}
			r.line = r.line[:0]
			r.long = false
		} else if len(r.line) < 256 {
			r.line = append(r.line, c)
		} else {
			r.long = true
		}
	}
	return len(b), nil
}

func loadNative() error {
	f, err := os.Open("native.json")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	cfg := native
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if d.Decode(&cfg) != nil || d.Decode(new(any)) != io.EOF {
		return fmt.Errorf("invalid native.json")
	}
	if filepath.Clean(cfg.Log) != cfg.Log || filepath.Base(cfg.Log) != "instruction.log" ||
		!(strings.HasPrefix(cfg.Log, "/tmp/") || strings.HasPrefix(cfg.Log, "/var/log/")) {
		return fmt.Errorf("expected an absolute instruction.log under /tmp or /var/log")
	}
	if cfg.TTS != "/usr/sbin/tts_play.sh" && cfg.TTS != "/usr/bin/tts_play.sh" {
		return fmt.Errorf("unsupported TTS helper")
	}
	native = cfg
	return nil
}

func executable(path string) bool {
	s, err := os.Stat(path)
	return err == nil && s.Mode().IsRegular() && s.Mode().Perm()&0111 != 0
}

type recognition struct {
	Header  struct{ Namespace, Name string }
	Payload struct {
		Final   json.RawMessage `json:"is_final"`
		Camel   json.RawMessage `json:"isFinal"`
		Results []struct{ Text string }
	}
	NewLine *string
}

func nativeText(line string) string {
	if len(line) > maxInstruction {
		return ""
	}
	var v recognition
	if json.Unmarshal([]byte(line), &v) != nil {
		return ""
	}
	if v.NewLine != nil {
		if v.Header.Name != "" || v.Header.Namespace != "" {
			return ""
		}
		var inner recognition
		if json.Unmarshal([]byte(*v.NewLine), &inner) != nil || inner.NewLine != nil {
			return ""
		}
		v = inner
	}
	if !strings.EqualFold(v.Header.Namespace, "SpeechRecognizer") || !strings.EqualFold(v.Header.Name, "RecognizeResult") {
		return ""
	}
	p := v.Payload
	if len(p.Results) == 0 || (p.Final == nil && p.Camel == nil) {
		return ""
	}
	for _, field := range []json.RawMessage{p.Final, p.Camel} {
		if field != nil && string(field) != "true" {
			return ""
		}
	}
	return strings.TrimSpace(p.Results[0].Text)
}

type nativeCounts struct{ lines, final, routed int }

func (c *nativeCounts) observe(line string) {
	c.lines++
	if text := nativeText(line); text != "" {
		c.final++
		if normalize(text) != "" {
			c.routed++
		}
	}
}

func (c nativeCounts) report() error {
	fmt.Printf("lines=%d final=%d routed=%d\n", c.lines, c.final, c.routed)
	if c.final == 0 {
		return fmt.Errorf("no supported final ASR result observed")
	}
	if c.routed == 0 {
		return fmt.Errorf("no matching Nezha command observed")
	}
	return nil
}

func sampleNative(r io.Reader) error {
	var c nativeCounts
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 4096), maxInstruction+2)
	for s.Scan() {
		c.observe(s.Text())
	}
	if err := s.Err(); err != nil {
		return err
	}
	return c.report()
}

func probeNative() error {
	helper := executable(native.TTS)
	fmt.Printf("arch=%s tts_executable=%t stock_tts_match=%t observation_seconds=20\n", runtime.GOARCH, helper, helper && stockHelper(native.TTS))
	var c nativeCounts
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	stop := watchInstructions(ctx, native.Log, c.observe)
	<-ctx.Done()
	stop()
	if err := c.report(); err != nil {
		return err
	}
	if !helper {
		return fmt.Errorf("TTS helper unavailable")
	}
	return nil
}
