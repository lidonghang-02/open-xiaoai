// Restricted OH2P client. No generic command execution or microphone streaming.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/cxjava/open-xiaoai/apps/client/services/connect"
	"github.com/cxjava/open-xiaoai/apps/client/services/monitor"
)

func must(e error) {
	if e != nil {
		log.Fatal(e)
	}
}
func normalize(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(strings.TrimPrefix(s, "小爱同学"), " ，,：:")
	s = strings.TrimRight(s, " 。！!？?")
	// Match upstream Open-XiaoAI: forward every non-empty final ASR result.
	// Trigger and interrupt rules belong to the server configuration.
	return s
}
func instruction(s string, final bool) string {
	b, _ := json.Marshal(map[string]any{"header": map[string]string{"namespace": "SpeechRecognizer", "name": "RecognizeResult"}, "payload": map[string]any{"is_final": final, "results": []any{map[string]string{"text": s}}}})
	return string(b)
}
func parse(line string) string {
	return normalize(nativeText(line))
}

// Stop the native XiaoAI dialog/player before our TTS starts. Fixed local
// commands, matching upstream Open-XiaoAI's stop/abort behavior; never accept
// commands from the network. Restarting mico_aivs_lab needs a short settling
// period: calling mibrain text_to_speech immediately returns invalid data.
var nativeAbortAt atomic.Int64
var nativeAbortedForTurn atomic.Bool

func abortNativeResponse() bool {
	if _, err := os.Stat("/usr/bin/mphelper"); err != nil {
		return false
	}
	restarted := false
	for _, argv := range [][]string{
		{"/usr/bin/mphelper", "pause"},
		{"/bin/ubus", "call", "mediaplayer", "player_stop", "{}"},
		{"/etc/init.d/mico_aivs_lab", "restart"},
	} {
		info, err := os.Stat(argv[0])
		if err != nil || info.IsDir() || info.Mode().Perm()&0111 == 0 {
			continue
		}
		c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		cmd := exec.CommandContext(c, argv[0], argv[1:]...)
		_ = cmd.Run()
		cancel()
		if argv[0] == "/etc/init.d/mico_aivs_lab" {
			restarted = true
		}
	}
	nativeAbortAt.Store(time.Now().UnixNano())
	return restarted
}

func wantsNativeAbort(payload *json.RawMessage) bool {
	if payload == nil {
		return false
	}
	var p struct {
		AbortNative string `json:"abort_native"`
	}
	return json.Unmarshal(*payload, &p) == nil && p.AbortNative == "1"
}

// stop_tts with abort_native=1 is sent by our server at the start of an AI
// turn. The client aborts the native cloud dialog there, so an LLM request can
// run in parallel and native speech is not heard before our answer. speak_text
// waits only for the remainder of the 3-second mibrain settling period.
func prepareNativeSpeech(ctx context.Context) {
	if _, err := os.Stat("/usr/bin/mphelper"); err != nil {
		return
	}
	if !nativeAbortedForTurn.Swap(false) {
		if !abortNativeResponse() {
			return
		}
	}
	last := nativeAbortAt.Load()
	if last == 0 {
		return
	}
	wait := 3*time.Second - time.Since(time.Unix(0, last))
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
}

// The helper path is fixed locally, never supplied over the network.
func speak(ctx context.Context, helper, text string) int {
	if text == "" || len(text) > 4096 || strings.ContainsRune(text, 0) {
		return 2
	}
	prepareNativeSpeech(ctx)
	stock := stockHelper(helper)
	if stock {
		text = stockArgument(text)
	}
	cmd := exec.CommandContext(ctx, helper, text)
	var receipt stockReceipt
	if stock {
		cmd.Stdout = &receipt
		cmd.WaitDelay = time.Second
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	err := cmd.Run()
	if subreaper {
		drainPlayer(ctx)
	}
	if err != nil || ctx.Err() != nil || (stock && !receipt.ok) {
		if ctx.Err() == context.Canceled {
			return 3
		}
		return 1
	}
	return 0
}

// This process runs only one helper at a time. Adopt orphaned grandchildren,
// including players that started a new session. Never target a system player.
var subreaper bool

func drainPlayer(ctx context.Context) {
	deadline := time.Time{}
	for {
		var status syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &status, syscall.WNOHANG, nil)
		if err == syscall.EINTR || pid > 0 {
			continue
		}
		if err != nil {
			return
		}
		if ctx.Err() != nil {
			if deadline.IsZero() {
				deadline = time.Now().Add(time.Second)
			}
			if time.Now().After(deadline) {
				log.Print("PLAYER_CLEANUP_FAILED")
				return
			}
			files, _ := filepath.Glob("/proc/self/task/*/children")
			for _, f := range files {
				for _, s := range strings.Fields(readText(f)) {
					if p, e := strconv.Atoi(s); e == nil && p > 1 {
						syscall.Kill(p, syscall.SIGKILL)
					}
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func audioPaths(lab bool) (string, string) {
	if lab {
		return "lab-instruction.log", "./lab-tts"
	}
	return native.Log, native.TTS
}

// Upstream Open-XiaoAI does not inject an offline TTS response; native
// XiaoAI keeps serving ordinary commands while the paired server is absent.
func offlineNotice(parent context.Context, lab bool, last *time.Time) func() {
	_ = parent
	_ = lab
	_ = last
	return func() {}
}
func session(parent context.Context, address string, config *tls.Config, check, lab bool, online func()) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	if check {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, 20*time.Second)
		defer stop()
	}
	h := &http.Client{Transport: &http.Transport{TLSClientConfig: config}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	dial, stop := context.WithTimeout(ctx, 8*time.Second)
	ws, _, e := websocket.Dial(dial, "wss://"+address+":4399/", &websocket.DialOptions{HTTPClient: h})
	stop()
	if e != nil {
		return e
	}
	defer ws.CloseNow()
	if online != nil {
		online()
	}
	peers.Store(1)
	defer peers.Store(0)
	fmt.Println("paired WSS connected")
	write := func(m connect.AppMessage) {
		c, done := context.WithTimeout(ctx, 3*time.Second)
		defer done()
		if wsjson.Write(c, ws, m) != nil {
			cancel()
		}
	}
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				c, done := context.WithTimeout(ctx, 5*time.Second)
				err := ws.Ping(c)
				done()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	path, helper := audioPaths(lab)
	var sample *os.File
	if check {
		sample, e = os.CreateTemp(".", "sample-*")
		if e != nil {
			return e
		}
		path = sample.Name()
		defer os.Remove(path)
		defer sample.Close()
	}
	var latest atomic.Value
	last := ""
	var seen time.Time
	stopMonitor := watchInstructions(ctx, path, func(line string) {
		text := parse(line)
		if text == "" || text == last && time.Since(seen) < 1500*time.Millisecond {
			return
		}
		last, seen = text, time.Now()
		body, _ := json.Marshal(monitor.FileMonitorEvent{Type: "NewLine", Line: instruction(text, true)})
		data := json.RawMessage(body)
		event := connect.NewEvent("instruction", &data)
		latest.Store(event.ID)
		write(connect.AppMessage{Event: &event})
	})
	defer stopMonitor()
	fmt.Println("LISTENING")
	reply := func(id string, code int) {
		b, _ := json.Marshal(map[string]int{"exit_code": code})
		resp := connect.DataResponse(b)
		resp.ID = id
		write(connect.AppMessage{Response: &resp})
	}
	receive := func() (*connect.Request, error) {
		for {
			var msg connect.AppMessage
			if e := wsjson.Read(ctx, ws, &msg); e != nil {
				return nil, e
			}
			r := msg.Request
			if r == nil {
				continue
			}
			var data struct{ Turn, Text string }
			if r.Payload == nil || json.Unmarshal(*r.Payload, &data) != nil || data.Turn == "" {
				reply(r.ID, 2)
				continue
			}
			if data.Turn != latest.Load() && data.Turn != "proactive" {
				reply(r.ID, 3)
				continue
			}
			return r, nil
		}
	}
	if check {
		return checkTurns(ctx, receive, sample, reply)
	}
	var playing context.CancelFunc
	var finished chan struct{}
	stopPlayback := func() {
		if playing != nil {
			playing()
			<-finished
			playing = nil
		}
	}
	defer stopPlayback()
	for {
		r, err := receive()
		if err != nil {
			return err
		}
		switch r.Command {
		case "stop_tts":
			stopPlayback()
			if wantsNativeAbort(r.Payload) {
				if abortNativeResponse() {
					nativeAbortedForTurn.Store(true)
				}
			}
			reply(r.ID, 0)
		case "speak_text":
			var data struct{ Text string }
			if json.Unmarshal(*r.Payload, &data) != nil {
				reply(r.ID, 2)
				continue
			}
			stopPlayback()
			c, end := context.WithTimeout(ctx, 60*time.Second)
			playing = end
			finished = make(chan struct{})
			go func(id, s string, done chan struct{}) {
				defer end()
				code := speak(c, helper, s)
				close(done)
				reply(id, code)
			}(r.ID, data.Text, finished)
		default:
			resp := connect.ErrorResponse(r.ID, fmt.Errorf("unsupported command"))
			write(connect.AppMessage{Response: &resp})
		}
	}
}
func main() {
	if runtime.GOARCH == "riscv64" && len(os.Args) == 2 && os.Args[1] == "-lab-stock-tts" {
		must(checkStockTTS())
		return
	}
	if runtime.GOARCH == "riscv64" && len(os.Args) == 2 && os.Args[1] == "-lab-recovery" {
		must(checkRecovery())
		return
	}
	if runtime.GOARCH == "riscv64" && len(os.Args) == 2 && os.Args[1] == "-lab-detach" {
		_, err := syscall.Setsid()
		must(err)
		must(os.WriteFile("detached.pid", []byte(strconv.Itoa(os.Getpid())), 0600))
		time.Sleep(10 * time.Second)
		must(os.WriteFile("detached.late", []byte("late"), 0600))
		return
	}
	if guard("speaker") {
		return
	}
	host := flag.String("host", "", "board IPv4")
	check := flag.Bool("check", false, "simulate ASR and TTS without accessing audio")
	probe := flag.Bool("native-check", false, "observe new native events for 20 seconds without connecting or playing")
	sample := flag.Bool("native-sample", false, "check JSON lines from stdin without printing text")
	var lab bool
	if runtime.GOARCH == "riscv64" {
		flag.BoolVar(&lab, "lab", false, "board-only loopback fixtures")
	}
	flag.Parse()
	if *sample {
		must(sampleNative(os.Stdin))
		return
	}
	if *probe || (!lab && !*check) {
		must(loadNative())
	}
	if *probe {
		must(probeNative())
		return
	}
	ip := net.ParseIP(*host)
	if ip == nil || ip.To4() == nil || (!ip.IsLoopback() && !ip.IsPrivate()) {
		log.Fatal("expected LAN or loopback IPv4")
	}
	cert, e := tls.LoadX509KeyPair("pair/speaker.pem", "pair/speaker.key")
	must(e)
	ca, e := os.ReadFile("pair/ca.pem")
	must(e)
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		log.Fatal("invalid CA")
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, ServerName: "nezha.local", RootCAs: pool, Certificates: []tls.Certificate{cert}}
	ctx, end := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer end()
	if *check {
		must(session(ctx, *host, cfg, true, false, nil))
		return
	}
	if lab && !ip.IsLoopback() {
		log.Fatal("lab mode requires loopback")
	}
	if !lab && !executable(native.TTS) {
		log.Fatal("firmware TTS helper unavailable")
	}
	_, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, 36, 1, 0, 0, 0, 0)
	subreaper = errno == 0
	if !subreaper {
		log.Print("SUBREAPER_UNAVAILABLE")
	}
	heartbeat()
	var lastNotice time.Time
	var offline func()
	defer func() {
		if offline != nil {
			offline()
		}
	}()
	delay := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := session(ctx, *host, cfg, false, lab, func() {
			if offline != nil {
				offline()
				offline = nil
			}
		})
		if ctx.Err() != nil {
			return
		}
		if offline == nil {
			offline = offlineNotice(ctx, lab, &lastNotice)
		}
		if time.Since(start) >= time.Minute {
			delay = time.Second
		}
		if err != nil {
			log.Printf("DISCONNECTED retry=%s (%T)", delay, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(15*time.Second, delay*2)
	}
}
