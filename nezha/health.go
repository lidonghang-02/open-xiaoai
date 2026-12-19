package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

func readText(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

var peers atomic.Int32

// Only a supervised child writes this file, in the guard's private tmpfs directory.
func heartbeat() {
	dir := os.Getenv("NEZHA_RUNTIME")
	if dir == "" {
		return
	}
	go func() {
		for seq := uint64(1); ; seq++ {
			s := fmt.Sprintf("pid=%d seq=%d peers=%d\n", os.Getpid(), seq, peers.Load())
			if os.WriteFile(dir+"/beat.new", []byte(s), 0600) == nil {
				os.Rename(dir+"/beat.new", dir+"/beat")
			}
			time.Sleep(3 * time.Second)
		}
	}()
}

func certificateState(role string, now time.Time) string {
	leaf := "server"
	if role == "speaker" {
		leaf = "speaker"
	}
	days := int(1e6)
	for _, name := range []string{"ca", leaf} {
		b, _ := pem.Decode([]byte(readText("pair/" + name + ".pem")))
		if b == nil {
			return "INVALID_PAIR"
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			return "INVALID_PAIR"
		}
		if now.Before(c.NotBefore) {
			return "WAIT_CLOCK"
		}
		if !now.Before(c.NotAfter) {
			return "EXPIRED_OR_CLOCK"
		}
		days = min(days, int(c.NotAfter.Sub(now).Hours()/24))
	}
	if days <= 30 {
		return fmt.Sprintf("RENEW_SOON days=%d", days)
	}
	return fmt.Sprintf("VALID days=%d", days)
}

func cpuSample() (uint64, uint64) {
	v := strings.Fields(strings.SplitN(readText("/proc/stat"), "\n", 2)[0])
	var total, idle uint64
	for i := 1; i < len(v) && i <= 8; i++ {
		n, _ := strconv.ParseUint(v[i], 10, 64)
		total += n
		if i == 4 || i == 5 {
			idle += n
		}
	}
	return total, idle
}

func health(dir, role string) {
	t0, i0 := cpuSample()
	time.Sleep(250 * time.Millisecond)
	t1, i1 := cpuSample()
	if t1 > t0 && i1 >= i0 && i1-i0 <= t1-t0 {
		fmt.Printf("cpu_busy_pct=%d\n", 100-100*(i1-i0)/(t1-t0))
	}
	fmt.Println("role="+role, readText(dir+"/beat"), "cert="+certificateState(role, time.Now()))
	fmt.Println("load="+readText("/proc/loadavg"), "temperature_mC="+readText("/sys/class/thermal/thermal_zone0/temp"))
	pid := readText(dir + "/child.pid")
	if pid == "" || strings.Trim(pid, "0123456789") != "" {
		fmt.Println("NO_CHILD")
		return
	}
	for _, line := range strings.Split(readText("/proc/"+pid+"/status"), "\n") {
		if strings.HasPrefix(line, "VmRSS:") || strings.HasPrefix(line, "Threads:") || strings.HasPrefix(line, "State:") {
			fmt.Println(line)
		}
	}
	if stat, err := os.Stat(dir + "/beat"); err != nil || time.Since(stat.ModTime()) > 12*time.Second {
		fmt.Println("STALE")
	}
}

// Resolve on each retry; TLS still verifies the pinned CA and nezha.local.
func endpoint(role, name string) string {
	if name == "auto" && role == "chat" {
		nic, err := net.InterfaceByName("br-lan")
		if err != nil {
			return ""
		}
		addrs, _ := nic.Addrs()
		for _, addr := range addrs {
			ip, _, _ := net.ParseCIDR(addr.String())
			if ip.To4() != nil && ip.IsPrivate() {
				return ip.String()
			}
		}
		return ""
	}
	if name == "@address" {
		name = readText("address")
	}
	if ip := net.ParseIP(name); ip != nil {
		if ip.To4() != nil && (ip.IsLoopback() || ip.IsPrivate()) {
			return ip.String()
		}
		return ""
	}
	if role != "speaker" || name == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ips, _ := net.DefaultResolver.LookupIP(ctx, "ip4", name)
	for _, ip := range ips {
		if ip.IsPrivate() || ip.IsLoopback() {
			return ip.String()
		}
	}
	return ""
}

func previousBinary(role string) string {
	name := "./chat-d1.previous"
	if role != "chat" {
		return ""
	}
	expected := os.Getenv("NEZHA_PREVIOUS_SHA256")
	if expected == "" {
		return ""
	}
	data, err := os.ReadFile(name)
	if err != nil || fmt.Sprintf("%x  chat-d1.previous", sha256.Sum256(data)) != expected {
		return ""
	}
	return name
}

// Generate into a new directory, then exchange only the speaker bundle.
func validatePair(dir string) error {
	for _, name := range []string{"server", "speaker"} {
		if _, err := tls.LoadX509KeyPair(filepath.Join(dir, name+".pem"), filepath.Join(dir, name+".key")); err != nil {
			return err
		}
	}
	return nil
}
