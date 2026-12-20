package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/cxjava/open-xiaoai/apps/client/services/connect"
)

func checkStockTTS() error {
	const helper = "./tts_play.sh"
	if !stockHelper(helper) {
		return fmt.Errorf("unexpected firmware TTS script")
	}
	if _, err := os.Stat("/usr/bin/mphelper"); !os.IsNotExist(err) {
		return fmt.Errorf("requires isolated fixture board")
	}
	for _, name := range []string{"ubus", "miplayer"} {
		got, err := exec.LookPath(name)
		wd, _ := os.Getwd()
		if err != nil || got != wd+"/"+name {
			return fmt.Errorf("missing fixture %s", name)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := os.WriteFile("fail", nil, 0600); err != nil {
		return err
	}
	defer os.Remove("fail")
	if err := exec.CommandContext(ctx, helper, "baseline").Run(); err != nil || readText("played") != "failed" {
		return fmt.Errorf("failure fixture did not reach player")
	}
	fmt.Println("REPRO stock player failed but script exited 0")
	if speak(ctx, helper, "failure") != 1 {
		return fmt.Errorf("masked player failure")
	}
	if err := os.Remove("fail"); err != nil {
		return err
	}
	for _, text := range []string{"已连接。", "-测试 \"quoted\"\\path\n第二行", "--loop"} {
		if err := os.Remove("played"); err != nil {
			return err
		}
		if speak(ctx, helper, text) != 0 || readText("played") != "ok" {
			return fmt.Errorf("stock script playback failure")
		}
		var payload struct {
			Text string
			Save int
		}
		if json.Unmarshal([]byte(readText("payload")), &payload) != nil || payload.Text != text || payload.Save != 1 {
			return fmt.Errorf("changed stock TTS argument")
		}
	}
	fmt.Println("PASS stock TTS receipt, JSON roundtrip and leading dash")
	return nil
}

// Run on the board against a fresh temporary pair; never set the system clock.
func checkRecovery() error {
	now := time.Now()
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{time.Unix(0, 0), "WAIT_CLOCK"}, {now, "VALID"},
		{now.AddDate(2, 0, -20), "RENEW_SOON"}, {now.AddDate(3, 0, 0), "EXPIRED_OR_CLOCK"},
	} {
		for _, role := range []string{"chat", "speaker"} {
			if got := certificateState(role, tc.at); !strings.HasPrefix(got, tc.want) {
				return fmt.Errorf("cert state %s: %s", role, got)
			}
		}
	}
	fmt.Println("PASS reset clock, validity, renewal warning and expiration")
	if endpoint("chat", "auto") == "" || endpoint("speaker", "localhost") != "127.0.0.1" || endpoint("speaker", "8.8.8.8") != "" {
		return fmt.Errorf("endpoint selection")
	}
	fmt.Println("PASS br-lan, local DNS and address restrictions")
	for _, tc := range []struct{ in, want string }{
		{"小爱同学，请连接测试", "请连接测试"},
		{"小爱同学，打开客厅灯", "打开客厅灯"},
		{"小爱同学，停止", "停止"},
		{"小爱同学，   ", ""},
	} {
		if got := normalize(tc.in); got != tc.want {
			return fmt.Errorf("instruction normalization %q: got %q want %q", tc.in, got, tc.want)
		}
	}
	fmt.Println("PASS client forwards all non-empty final ASR text")
	file, err := os.CreateTemp(".", "sample-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	suffix := strings.Repeat("x", 160) + "\n"
	fmt.Fprint(file, "old\n", suffix)
	events := make(chan string, 8)
	stop := watchInstructions(context.Background(), file.Name(), func(line string) { events <- line })
	defer stop()
	time.Sleep(250 * time.Millisecond)
	if err := os.WriteFile(file.Name(), []byte("new\n"+suffix), 0600); err != nil {
		return err
	}
	select {
	case s := <-events:
		if s != "new" {
			return fmt.Errorf("stale instruction after overwrite")
		}
	case <-time.After(time.Second):
		return fmt.Errorf("equal size overwrite missed")
	}
	fmt.Println("PASS equal-size rewrite with identical suffix")
	return nil
}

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
	if next(gap) != nil {
		return fmt.Errorf("ordinary command was not left to native XiaoAI")
	}
	fmt.Fprintln(file, instruction("请连接测试", false))
	line := instruction("小爱同学，请连接测试。", true)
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
		if r == nil || r.Command != "speak_text" || r.Payload == nil || !strings.Contains(string(*r.Payload), "已连接，语音测试成功。") {
			return fmt.Errorf("wrong connection reply")
		}
		reply(r.ID, 0)
		fmt.Fprintln(file, instruction("请连接测试", true))
		if next(gap) != nil {
			return fmt.Errorf("duplicate reply")
		}
		fmt.Println("PASS split line and dedup")
	}
	variant := strings.NewReplacer("SpeechRecognizer", "speechrecognizer", "RecognizeResult", "recognizeresult", "is_final", "isFinal").Replace(instruction("小爱同学，请今天几号。", true))
	if err := json.NewEncoder(file).Encode(map[string]string{"NewLine": variant}); err != nil {
		return err
	}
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
	fmt.Fprintln(file, instruction("请播报测试", true))
	stop = next(wait)
	if stop == nil || stop.Command != "stop_tts" {
		return fmt.Errorf("missing stop")
	}
	reply(stop.ID, 0)
	r = next(wait)
	if r == nil || r.Command != "speak_text" || r.Payload == nil || !strings.Contains(string(*r.Payload), "这是语音播报测试") {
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
	fmt.Fprintln(file, strings.Repeat(" ", maxInstruction+1)+instruction("请旧指令", true))
	fmt.Fprintln(file, instruction("请新指令", true))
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
	fmt.Fprintln(nextFile, instruction("请旧回答", true))
	if err := os.Rename(nextFile.Name(), file.Name()); err != nil {
		return err
	}
	old := next(wait)
	if old == nil || old.Command != "stop_tts" {
		return fmt.Errorf("missing first event after rotation")
	}
	fmt.Fprintln(nextFile, instruction("请连接测试", true))
	time.Sleep(gap)
	reply(old.ID, 0)
	stop = next(wait)
	if stop == nil || stop.Command != "stop_tts" {
		return fmt.Errorf("obsolete playback after follow-up")
	}
	reply(stop.ID, 0)
	r = next(wait)
	if r == nil || r.Command != "speak_text" || r.Payload == nil || !strings.Contains(string(*r.Payload), "已连接，语音测试成功。") {
		return fmt.Errorf("latest turn lost")
	}
	reply(r.ID, 0)
	if next(gap) != nil {
		return fmt.Errorf("late obsolete playback")
	}
	fmt.Println("PASS rotate and supersede")
	return nil
}
