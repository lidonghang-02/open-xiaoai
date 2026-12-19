// Main for the offline Open-XiaoAI Chat build. Pair once in a private directory.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"flag"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"time"
)

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func pair() {
	now := time.Now()
	if now.Year() < 2026 {
		log.Fatal("synchronize board clock first")
	}
	must(os.Mkdir("pair", 0700))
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
		must(os.WriteFile("pair/"+file, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}), 0600))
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
	fmt.Println("Pair created. Copy only ca.pem, speaker.pem and speaker.key to OH2P.")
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
	setup := flag.Bool("pair", false, "create a new local pairing; refuses overwrite")
	bind := flag.String("bind", "127.0.0.1", "board IPv4 address")
	flag.Parse()
	if *setup {
		pair()
		return
	}
	ip := net.ParseIP(*bind)
	if ip == nil || ip.To4() == nil || (!ip.IsLoopback() && !ip.IsPrivate()) {
		log.Fatal("expected LAN or loopback IPv4")
	}
	cfg := defaultConfig()
	cfg.Server = ServerConfig{Host: *bind, Port: 4399}
	cfg.LLM = LLMConfig{BaseURL: "http://127.0.0.1:1", Model: "offline"}
	cfg.Greeting = ""
	cfg.ReplyPrefix = ""
	cfg.CallAIKeywords = []string{"问哪吒"}
	cfg.Interrupt = InterruptConfig{Keywords: []string{"停止", "别说了"}, MatchMode: "exact"}
	cfg.CustomReplies = []CustomReply{{Match: "问哪吒连接测试", Text: "哪吒已连接，语音测试成功。"}, {Match: "问哪吒播报测试", Text: "这是哪吒的播报测试。你可以说停止，检查能否打断这段语音。"}}
	speaker := NewSpeaker()
	app := newAppRuntime("", cfg, speaker, NewEngine(cfg, speaker))
	log.SetFlags(0)
	log.SetPrefix("OHA ")
	log.SetOutput(statusOnly{})
	fmt.Println("Open-XiaoAI offline paired WSS", *bind, 4399)
	if err := startServer(context.Background(), app); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Do not keep recognition text or RPC payloads in logs.
type statusOnly struct{}

func (statusOnly) Write(b []byte) (int, error) {
	for _, s := range []string{"TTS_FAILED", "TTS_OK"} {
		if string(b) == "OHA "+s+"\n" {
			fmt.Println(s)
		}
	}
	return len(b), nil
}
