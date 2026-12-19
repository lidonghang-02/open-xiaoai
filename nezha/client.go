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
	"strings"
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
	if s == "停止" || s == "别说了" {
		return s
	}
	if !strings.HasPrefix(s, "问哪吒") {
		return ""
	}
	return "问哪吒" + strings.TrimLeft(strings.TrimPrefix(s, "问哪吒"), " ，,：:")
}
func instruction(s string, final bool) string {
	b, _ := json.Marshal(map[string]any{"header": map[string]string{"namespace": "SpeechRecognizer", "name": "RecognizeResult"}, "payload": map[string]any{"is_final": final, "results": []any{map[string]string{"text": s}}}})
	return string(b)
}
func parse(line string) string {
	var v struct {
		Header  struct{ Namespace, Name string }
		Payload struct {
			Final   bool `json:"is_final"`
			Results []struct{ Text string }
		}
	}
	if json.Unmarshal([]byte(line), &v) != nil || v.Header.Namespace != "SpeechRecognizer" || v.Header.Name != "RecognizeResult" || !v.Payload.Final || len(v.Payload.Results) == 0 {
		return ""
	}
	return normalize(v.Payload.Results[0].Text)
}

// The only executable is the local firmware TTS helper. Text is a single argument.
func speak(ctx context.Context, text string) int {
	if text == "" || len(text) > 4096 || strings.ContainsRune(text, 0) {
		return 2
	}
	cmd := exec.CommandContext(ctx, "/usr/sbin/tts_play.sh", text)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if cmd.Run() != nil {
		return 1
	}
	return 0
}
func session(address string, config *tls.Config, check bool) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if check {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, 10*time.Second)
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
	path := monitor.InstructionFilePath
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
	m := monitor.NewFileMonitor()
	last := ""
	var seen time.Time
	m.Start(path, func(ev monitor.FileMonitorEvent) {
		if ev.Type != "NewLine" {
			return
		}
		text := parse(ev.Line)
		if text == "" || text == last && time.Since(seen) < 1500*time.Millisecond {
			return
		}
		last, seen = text, time.Now()
		body, _ := json.Marshal(monitor.FileMonitorEvent{Type: "NewLine", Line: instruction(text, true)})
		data := json.RawMessage(body)
		event := connect.NewEvent("instruction", &data)
		write(connect.AppMessage{Event: &event})
	})
	defer m.Stop()
	if check {
		time.Sleep(350 * time.Millisecond)
		fmt.Fprintln(sample, instruction("打开客厅灯", true))
		fmt.Fprintln(sample, instruction("问哪吒播报测试", false))
		fmt.Fprintln(sample, instruction("小爱同学，问哪吒，连接测试。", true))
		fmt.Fprintln(sample, instruction("问哪吒连接测试", true))
	}
	reply := func(id string, code int) {
		b, _ := json.Marshal(map[string]int{"exit_code": code})
		resp := connect.DataResponse(b)
		resp.ID = id
		write(connect.AppMessage{Response: &resp})
	}
	var playing context.CancelFunc
	defer func() {
		if playing != nil {
			playing()
		}
	}()
	stage := 0
	for {
		var msg connect.AppMessage
		if e := wsjson.Read(ctx, ws, &msg); e != nil {
			return e
		}
		r := msg.Request
		if r == nil {
			continue
		}
		switch r.Command {
		case "stop_tts":
			if playing != nil {
				playing()
				playing = nil
			}
			reply(r.ID, 0)
			if check {
				switch stage {
				case 0, 2:
					stage++
				case 4:
					fmt.Println("PASS stop command")
					return nil
				default:
					return fmt.Errorf("unexpected stop %d", stage)
				}
			}
		case "speak_text":
			var text string
			if r.Payload == nil || json.Unmarshal(*r.Payload, &text) != nil {
				reply(r.ID, 2)
				continue
			}
			if check {
				switch {
				case stage == 1 && text == "哪吒已连接，语音测试成功。":
					reply(r.ID, 0)
					fmt.Println("PASS connection reply")
					stage++
					time.Sleep(250 * time.Millisecond)
					fmt.Fprintln(sample, instruction("问哪吒，播报测试", true))
				case stage == 3 && strings.HasPrefix(text, "这是哪吒的播报测试"):
					reply(r.ID, 1)
					fmt.Println("injected exit 1")
					stage++
					time.Sleep(250 * time.Millisecond)
					fmt.Fprintln(sample, instruction("停止", true))
				default:
					return fmt.Errorf("unexpected reply at stage %d", stage)
				}
				continue
			}
			if playing != nil {
				playing()
			}
			c, end := context.WithTimeout(ctx, 60*time.Second)
			playing = end
			go func(id, s string) { defer end(); reply(id, speak(c, s)) }(r.ID, text)
		default:
			resp := connect.ErrorResponse(r.ID, fmt.Errorf("unsupported command"))
			write(connect.AppMessage{Response: &resp})
		}
	}
}
func main() {
	host := flag.String("host", "", "board IPv4")
	check := flag.Bool("check", false, "simulate ASR and TTS without accessing audio")
	flag.Parse()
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
	if *check {
		must(session(*host, cfg, true))
		return
	}
	if _, e := os.Stat("/usr/sbin/tts_play.sh"); e != nil {
		log.Fatal("firmware TTS helper unavailable")
	}
	for {
		if err := session(*host, cfg, false); err != nil {
			log.Println(err)
		}
		time.Sleep(5 * time.Second)
	}
}
