// Standalone OH2P stock-firmware audio checks for the Nezha USB host.
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const usbID = "2717:d002"

func findCard(root string) (string, error) {
	paths, err := filepath.Glob(root + "/card[0-9]*/usbid")
	if err != nil {
		return "", err
	}
	found := ""
	for _, path := range paths {
		id, err := os.ReadFile(path)
		if err != nil || !strings.EqualFold(strings.TrimSpace(string(id)), usbID) {
			continue
		}
		if found != "" {
			return "", fmt.Errorf("multiple matching USB devices")
		}
		found = filepath.Dir(path)
	}
	if found == "" {
		return "", fmt.Errorf("OH2P USB audio not attached to Nezha")
	}
	return found, nil
}

// Only ask the specified speaker for its MediaRenderer advertisement.
func renderer(host string) error {
	ip := net.ParseIP(host)
	if ip.To4() == nil || !ip.IsPrivate() {
		return fmt.Errorf("expected private speaker IPv4")
	}
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: ip, Port: 1900})
	if err != nil {
		return err
	}
	defer c.Close()
	const target = "urn:schemas-upnp-org:device:MediaRenderer:1"
	for i := 0; i < 2; i++ {
		c.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err = fmt.Fprintf(c, "M-SEARCH * HTTP/1.1\r\nHOST: %s:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: %s\r\n\r\n", ip, target); err != nil {
			return err
		}
		b := make([]byte, 4096)
		n, err := c.Read(b)
		if err == nil && strings.HasPrefix(string(b[:n]), "HTTP/1.1 200") && strings.Contains(string(b[:n]), target) {
			fmt.Println("MEDIA_RENDERER_ADVERTISED")
			return nil
		}
	}
	fmt.Println("NO_RENDERER_REPLY")
	return nil
}

func tone() []byte {
	const rate = 48000
	b := make([]byte, rate*4)
	for i := 0; i < rate; i++ {
		j := i % (rate / 2)
		if j >= rate/3 {
			continue
		}
		f := 440.0
		if i >= rate/2 {
			f = 660
		}
		gain := float64(min(j, rate/3-j, 480)) / 480
		x := uint16(int16(1200 * gain * math.Sin(2*math.Pi*f*float64(j)/rate)))
		binary.LittleEndian.PutUint16(b[4*i:], x)
		binary.LittleEndian.PutUint16(b[4*i+2:], x)
	}
	return b
}

func level(b []byte) float64 {
	sum := 0.0
	for i := 0; i+1 < len(b); i += 2 {
		x := float64(int16(binary.LittleEndian.Uint16(b[i:]))) / 32768
		sum += x * x
	}
	return 10 * math.Log10(max(1e-12, sum/float64(len(b)/2)))
}

func audio(card string, play, meter bool) error {
	name := filepath.Base(card)
	dev := "plughw:" + strings.TrimPrefix(name, "card") + ",0"
	fmt.Println("OH2P", name)
	stream, err := os.ReadFile(card + "/stream0")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(stream), "\n") {
		s := strings.TrimSpace(line)
		if s == "Playback:" || s == "Capture:" || strings.HasPrefix(s, "Format:") || strings.HasPrefix(s, "Channels:") || strings.HasPrefix(s, "Rates:") {
			fmt.Println(s)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if play {
		cmd := exec.CommandContext(ctx, "aplay", "-q", "-D", dev, "-t", "raw", "-f", "S16_LE", "-c", "2", "-r", "48000")
		cmd.Stdin = bytes.NewReader(tone())
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return err
		}
		fmt.Println("PLAYBACK_WRITE_OK")
	}
	if meter {
		cmd := exec.CommandContext(ctx, "arecord", "-q", "-D", dev, "-t", "raw", "-f", "S16_LE", "-c", "1", "-r", "16000", "-d", "6")
		cmd.Stderr = os.Stderr
		pipe, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		if err = cmd.Start(); err != nil {
			return err
		}
		b := make([]byte, 32000)
		for i := 1; i <= 6; i++ {
			if _, err = io.ReadFull(pipe, b); err != nil {
				cmd.Process.Kill()
				cmd.Wait()
				return err
			}
			fmt.Printf("second=%d RMS=%.1f dBFS\n", i, level(b))
		}
		if err = cmd.Wait(); err != nil {
			return err
		}
		fmt.Println("CAPTURE_READ_OK")
	}
	return nil
}

func main() {
	log.SetFlags(0)
	host := flag.String("renderer", "", "check speaker MediaRenderer advertisement")
	play := flag.Bool("tone", false, "play two quiet tones")
	meter := flag.Bool("meter", false, "six seconds of RMS only; no audio saved")
	check := flag.Bool("check", false, "board-side synthetic PCM and device-selection tests")
	flag.Parse()
	if *host != "" {
		if err := renderer(*host); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *check {
		if err := selfCheck(); err != nil {
			log.Fatal(err)
		}
		fmt.Println("AUDIO_CHECK_PASS")
		return
	}
	card, err := findCard("/proc/asound")
	if err != nil {
		log.Fatal(err)
	}
	if err = audio(card, *play, *meter); err != nil {
		log.Fatal(err)
	}
}

func selfCheck() error {
	dir, err := os.MkdirTemp(".", "audio-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	for i, id := range []string{"0000:0000", usbID, usbID} {
		d := filepath.Join(dir, fmt.Sprintf("card%d", i))
		if err = os.Mkdir(d, 0700); err != nil {
			return err
		}
		if err = os.WriteFile(d+"/usbid", []byte(id+"\n"), 0600); err != nil {
			return err
		}
		card, e := findCard(dir)
		if (i == 1 && (e != nil || card != d)) || (i != 1 && e == nil) {
			return fmt.Errorf("card selection failed")
		}
	}
	b := tone()
	if len(b) != 192000 || level(b) < -36 || level(b) > -30 || level(b[64000:96000]) > -119 {
		return fmt.Errorf("PCM check failed")
	}
	return nil
}
