// Main for the offline Open-XiaoAI Chat build. Pair once in a private directory.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/cxjava/open-xiaoai/apps/client/services/connect"
)

var pico *picoClient

// Bound the lifetime of a peer that vanished without a TCP close.
func watchPeer(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c, done := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Ping(c)
			done()
			if err != nil {
				conn.CloseNow()
				return
			}
		}
	}
}

func speakerCommand(command, turn, text string, timeout uint64, abortNative bool) int {
	payload := map[string]string{"turn": turn, "text": text}
	if abortNative {
		payload["abort_native"] = "1"
	}
	resp, err := connect.GetRPC().CallRemote(command, payload, &timeout)
	var result struct {
		Exit *int `json:"exit_code"`
	}
	if err != nil || (resp.Code != nil && *resp.Code != 0) || resp.Data == nil ||
		json.Unmarshal(*resp.Data, &result) != nil || result.Exit == nil {
		return -1
	}
	return *result.Exit
}

// The upstream event worker is ordered, and RPC responses are handled by a
// separate reader. Wait for stop here, but never block new stops on playback.
func offlineTurn(cfg *AppConfig, turn, text string, decision instructionDecision) {
	if turn == "" || decision == instructionDecisionIgnore {
		return
	}
	if speakerCommand("stop_tts", turn, "", 1500, decision == instructionDecisionCallAI) != 0 {
		log.Print("STOP_FAILED")
		return
	}
	if decision != instructionDecisionCallAI {
		return
	}
	speakAsync := func(answer string) {
		go func() {
			switch speakerCommand("speak_text", turn, answer, 65000, false) {
			case 0:
				log.Print("TTS_OK")
			case 3:
				log.Print("TTS_SUPERSEDED")
			default:
				log.Print("TTS_FAILED")
			}
		}()
	}
	answer := "已连接，当前是语音测试模式。"
	for _, r := range cfg.CustomReplies {
		if r.Match == text {
			speakAsync(r.Text)
			return
		}
	}
	if pico != nil {
		// Query PicoClaw asynchronously so stop_tts/new turns are never
		// blocked by model latency. The client rejects stale turn IDs.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			reply, err := pico.Ask(ctx, text)
			reply = cleanSpeech(reply)
			if err != nil || strings.TrimSpace(reply) == "" {
				log.Print("PICO_ERROR")
				reply = "出错了，请稍后再试吧。"
			}
			speakAsync(reply)
		}()
		return
	}
	speakAsync(answer)
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func pair(dir string) {
	now := time.Now()
	if now.Year() < 2026 {
		log.Fatal("synchronize board clock first")
	}
	must(os.Mkdir(dir, 0700))
	caPub, caKey, e := ed25519.GenerateKey(rand.Reader)
	must(e)
	cert := func(serial int64) *x509.Certificate {
		return &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: now.Add(-24 * time.Hour), NotAfter: now.AddDate(2, 0, 0), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature}
	}
	ca := cert(1)
	ca.IsCA = true
	ca.KeyUsage |= x509.KeyUsageCertSign
	ca.Subject.CommonName = "Nezha pairing"
	write := func(file, kind string, b []byte) {
		must(os.WriteFile(dir+"/"+file, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}), 0600))
	}
	der, e := x509.CreateCertificate(rand.Reader, ca, ca, caPub, caKey)
	must(e)
	write("ca.pem", "CERTIFICATE", der)
	for i, name := range []string{"server", "speaker"} {
		pub, key, e := ed25519.GenerateKey(rand.Reader)
		must(e)
		leaf := cert(int64(i + 2))
		leaf.Subject.CommonName = name
		if i == 0 {
			leaf.DNSNames = []string{"nezha.local"}
			leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		} else {
			leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		}
		der, e = x509.CreateCertificate(rand.Reader, leaf, ca, pub, caKey)
		must(e)
		write(name+".pem", "CERTIFICATE", der)
		raw, e := x509.MarshalPKCS8PrivateKey(key)
		must(e)
		write(name+".key", "PRIVATE KEY", raw)
	}
	must(validatePair(dir))
	fmt.Println("Pair created in", dir, "Copy only ca.pem, speaker.pem and speaker.key to OH2P.")
}
func servePaired(s *http.Server, l net.Listener) error {
	pool := x509.NewCertPool()
	data, e := os.ReadFile("pair/ca.pem")
	if e != nil {
		return e
	}
	if !pool.AppendCertsFromPEM(data) {
		return fmt.Errorf("invalid CA")
	}
	s.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	s.ReadHeaderTimeout = 5 * time.Second
	return s.ServeTLS(l, "pair/server.pem", "pair/server.key")
}
func main() {
	if guard("chat") {
		return
	}
	setup := flag.Bool("pair", false, "create a new local pairing; refuses overwrite")
	renew := flag.Bool("renew", false, "stage a fresh pair in pair.next")
	bind := flag.String("bind", "127.0.0.1", "board IPv4 address")
	picoConfig := flag.String("pico-config", "", "local PicoClaw bridge JSON")
	flag.Parse()
	if *picoConfig != "" {
		c, err := loadPicoConfig(*picoConfig)
		if err != nil {
			log.Fatal(err)
		}
		pico = c
	}
	if *setup {
		pair("pair")
		return
	}
	if *renew {
		pair("pair.next")
		return
	}
	ip := net.ParseIP(*bind)
	if ip == nil || ip.To4() == nil || (!ip.IsLoopback() && !ip.IsPrivate()) {
		log.Fatal("expected LAN or loopback IPv4")
	}
	cfg := defaultConfig()
	heartbeat()
	cfg.Server = ServerConfig{Host: *bind, Port: 4399}
	cfg.LLM = LLMConfig{BaseURL: "http://127.0.0.1:1", Model: "offline"}
	cfg.Greeting = ""
	cfg.ReplyPrefix = ""
	// Upstream Open-XiaoAI rules: custom_replies exact match first, then
	// call_ai_keywords prefix match (default: 请, 你), then interrupt keywords.
	// The client forwards every final ASR line; filtering happens here.
	cfg.CallAIKeywords = []string{"请", "你"}
	cfg.Interrupt = InterruptConfig{Keywords: []string{"闭嘴", "停止", "暂停", "停一下", "不要说了", "别说了"}, MatchMode: "prefix"}
	connReply := "已连接，语音测试成功。"
	broadcastReply := "这是语音播报测试。你可以说停止，检查能否打断这段语音。"
	cfg.CustomReplies = []CustomReply{
		{Match: "连接测试", Text: connReply},
		{Match: "请连接测试", Text: connReply},
		{Match: "你连接测试", Text: connReply},
		{Match: "播报测试", Text: broadcastReply},
		{Match: "请播报测试", Text: broadcastReply},
		{Match: "你播报测试", Text: broadcastReply},
	}
	speaker := NewSpeaker()
	app := newAppRuntime("", cfg, speaker, NewEngine(cfg, speaker))
	log.SetFlags(0)
	log.SetPrefix("OHA ")
	log.SetOutput(statusOnly{})
	if pico != nil {
		go pico.Run(context.Background(), func(reply string) {
			reply = cleanSpeech(reply)
			if strings.TrimSpace(reply) == "" {
				return
			}
			switch speakerCommand("speak_text", "proactive", reply, 65000, false) {
			case 0:
				log.Print("TTS_OK")
			case 3:
				log.Print("TTS_SUPERSEDED")
			default:
				log.Print("TTS_FAILED")
			}
		})
	}
	fmt.Println("Open-XiaoAI paired WSS", *bind, 4399)
	if err := startServer(context.Background(), app); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Do not keep recognition text or RPC payloads in logs.
type statusOnly struct{}

func (statusOnly) Write(b []byte) (int, error) {
	for _, s := range []string{"TTS_FAILED", "TTS_OK", "STOP_FAILED", "TTS_SUPERSEDED", "PICO_ERROR"} {
		if string(b) == "OHA "+s+"\n" {
			fmt.Println(s)
		}
	}
	return len(b), nil
}
