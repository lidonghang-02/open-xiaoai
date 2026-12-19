package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/cxjava/open-xiaoai/apps/client/services/connect"
)

// Keep reading while delaying an acknowledgement; a blocking fake speaker
// would hide any speak_text that the server sent before stop completed.
func checkTurns(ctx context.Context, receive func() (*connect.Request, error), file *os.File, reply func(string, int)) error {
	requests := make(chan *connect.Request, 16)
	go func() {
		defer close(requests)
		for {
			r, err := receive()
			if err != nil {
				return
			}
			select {
			case requests <- r:
			case <-ctx.Done():
				return
			}
		}
	}()
	next := func(d time.Duration) *connect.Request {
		select {
		case req, ok := <-requests:
			if !ok {
				return &connect.Request{Command: "disconnected"}
			}
			return req
		case <-time.After(d):
			return nil
		}
	}
	const wait = 2 * time.Second
	const gap = 350 * time.Millisecond
	time.Sleep(gap)
	fmt.Fprintln(file, instruction("打开客厅灯", true))
	fmt.Fprintln(file, instruction("问哪吒播报测试", false))
	line := instruction("小爱同学，问哪吒，连接测试。", true)
	cut := strings.Index(line, "哪") + 1
	fmt.Fprint(file, line[:cut])
	time.Sleep(gap)
	fmt.Fprintln(file, line[cut:])
	split := next(wait)
	if split == nil {
		fmt.Println("FAIL split line lost")
	} else {
		if split.Command != "stop_tts" {
			return fmt.Errorf("missing initial stop")
		}
		reply(split.ID, 0)
		r := next(wait)
		if r == nil || r.Command != "speak_text" || r.Payload == nil || !strings.Contains(string(*r.Payload), "哪吒已连接，语音测试成功。") {
			return fmt.Errorf("wrong connection reply")
		}
		reply(r.ID, 0)
		fmt.Fprintln(file, instruction("问哪吒连接测试", true))
		if next(gap) != nil {
			return fmt.Errorf("duplicate reply")
		}
		fmt.Println("PASS split line and dedup")
	}
	fmt.Fprintln(file, instruction("问哪吒，今天几号", true))
	stop := next(wait)
	if stop == nil || stop.Command != "stop_tts" {
		return fmt.Errorf("FAIL ordinary reply before stop")
	}
	if next(gap) != nil {
		return fmt.Errorf("FAIL ordinary reply before stop acknowledgement")
	}
	reply(stop.ID, 0)
	r := next(wait)
	if r == nil || r.Command != "speak_text" || r.Payload == nil || !strings.Contains(string(*r.Payload), "当前是语音测试模式") {
		return fmt.Errorf("missing ordinary reply")
	}
	reply(r.ID, 0)
	fmt.Println("PASS delayed stop")
	if split == nil {
		return fmt.Errorf("incomplete split test")
	}
	fmt.Fprintln(file, instruction("问哪吒，播报测试", true))
	stop = next(wait)
	if stop == nil || stop.Command != "stop_tts" {
		return fmt.Errorf("missing stop")
	}
	reply(stop.ID, 0)
	r = next(wait)
	if r == nil || r.Command != "speak_text" || r.Payload == nil || !strings.Contains(string(*r.Payload), "这是哪吒的播报测试") {
		return fmt.Errorf("wrong test reply")
	}
	reply(r.ID, 1)
	fmt.Fprintln(file, instruction("停止", true))
	stop = next(wait)
	if stop == nil || stop.Command != "stop_tts" {
		return fmt.Errorf("missing explicit stop")
	}
	reply(stop.ID, 0)
	fmt.Println("PASS stop command")
	// Truncate while a partial line is buffered. Refill with an oversize
	// record ending in a valid-looking command, then a valid new request.
	fmt.Fprint(file, line[:cut])
	time.Sleep(gap)
	if err := file.Truncate(0); err != nil {
		return err
	}
	if _, err := file.Seek(0, 0); err != nil {
		return err
	}
	fmt.Fprintln(file, strings.Repeat(" ", maxInstruction+1)+instruction("问哪吒旧指令", true))
	fmt.Fprintln(file, instruction("问哪吒新指令", true))
	stop = next(wait)
	if stop == nil || stop.Command != "stop_tts" {
		return fmt.Errorf("truncated file missed")
	}
	reply(stop.ID, 1)
	if next(gap) != nil {
		return fmt.Errorf("spoken after failed stop")
	}
	fmt.Println("PASS truncate, oversized line, failed stop")

	// Rotate with an incomplete line; the new file already has a full event.
	fmt.Fprint(file, line[:cut])
	time.Sleep(gap)
	nextFile, err := os.CreateTemp(".", "sample-*")
	if err != nil {
		return err
	}
	defer nextFile.Close()
	defer os.Remove(nextFile.Name())
	fmt.Fprintln(nextFile, instruction("问哪吒旧回答", true))
	if err := os.Rename(nextFile.Name(), file.Name()); err != nil {
		return err
	}
	old := next(wait)
	if old == nil || old.Command != "stop_tts" {
		return fmt.Errorf("missing first event after rotation")
	}
	fmt.Fprintln(nextFile, instruction("问哪吒连接测试", true))
	time.Sleep(gap)
	reply(old.ID, 0)
	stop = next(wait)
	if stop == nil || stop.Command != "stop_tts" {
		return fmt.Errorf("obsolete playback after follow-up")
	}
	reply(stop.ID, 0)
	r = next(wait)
	if r == nil || r.Command != "speak_text" || r.Payload == nil || !strings.Contains(string(*r.Payload), "哪吒已连接，语音测试成功。") {
		return fmt.Errorf("latest turn lost")
	}
	reply(r.ID, 0)
	if next(gap) != nil {
		return fmt.Errorf("late obsolete playback")
	}
	fmt.Println("PASS rotate and supersede")
	return nil
}
