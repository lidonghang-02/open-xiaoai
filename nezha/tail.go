package main

import (
	"bytes"
	"context"
	"os"
	"time"
)

// The firmware writes newline-delimited JSON. A temporary EOF is not a
// delimiter, even if the portion written so far happens to be valid JSON.
const maxInstruction = 64 << 10

type lineBuffer struct {
	pending []byte
	discard bool
}

func (b *lineBuffer) feed(p []byte, emit func(string)) {
	for len(p) > 0 {
		part, rest, complete := bytes.Cut(p, []byte{'\n'})
		if len(b.pending)+len(part) > maxInstruction {
			b.discard = true
		}
		if !b.discard {
			b.pending = append(b.pending, part...)
		}
		if !complete {
			return
		}
		if !b.discard && len(b.pending) > 0 {
			emit(string(b.pending))
		}
		b.pending = b.pending[:0]
		b.discard = false
		p = rest
	}
}

// Skip pre-existing instructions, but start replacement/new files at byte 0.
// Compare the previous suffix to catch truncate-and-refill between polls.
func watchInstructions(ctx context.Context, path string, emit func(string)) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	initial, _ := os.Stat(path)
	var prefix, initialTail []byte
	if initial != nil {
		if f, err := os.Open(path); err == nil {
			n := min(initial.Size(), int64(128))
			prefix = make([]byte, n)
			initialTail = make([]byte, n)
			f.ReadAt(prefix, 0)
			f.ReadAt(initialTail, initial.Size()-n)
			f.Close()
		}
	}
	go func() {
		defer close(done)
		var file *os.File
		defer func() {
			if file != nil {
				file.Close()
			}
		}()
		var prev os.FileInfo
		var pos int64
		var lines lineBuffer
		var anchor []byte
		var buf [8192]byte
		poll := func() {
			info, err := os.Stat(path)
			if err != nil {
				return
			}
			if file == nil || !os.SameFile(prev, info) {
				f, err := os.Open(path)
				if err != nil {
					return
				}
				if file != nil {
					file.Close()
				}
				file, prev = f, info
				pos, lines, anchor = 0, lineBuffer{}, nil
				if initial != nil && os.SameFile(initial, info) {
					pos = initial.Size()
					anchor = initialTail
					if pos > 0 && pos <= info.Size() {
						file.ReadAt(buf[:1], pos-1)
						lines.discard = buf[0] != '\n'
					}
				} else {
					prefix = nil
				}
				initial = nil
			}
			if pos == info.Size() && info.ModTime() == prev.ModTime() {
				return
			}
			prev = info
			if pos > info.Size() || len(anchor) > 0 && !matchesSuffix(file, pos, anchor) || len(prefix) > 0 && !matchesSuffix(file, int64(len(prefix)), prefix) {
				pos, lines, anchor = 0, lineBuffer{}, nil
				prefix = nil
			}
			for pos < info.Size() && ctx.Err() == nil {
				n, err := file.ReadAt(buf[:min(int64(len(buf)), info.Size()-pos)], pos)
				if n > 0 {
					if len(prefix) < 128 {
						prefix = append(prefix, buf[:min(n, 128-len(prefix))]...)
					}
					lines.feed(buf[:n], emit)
					pos += int64(n)
					anchor = append(anchor, buf[:n]...)
					if len(anchor) > 128 {
						anchor = append(anchor[:0], anchor[len(anchor)-128:]...)
					}
				}
				if err != nil || n == 0 {
					break
				}
			}
		}
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				poll()
			}
		}
	}()
	return func() { cancel(); <-done }
}

func matchesSuffix(f *os.File, pos int64, anchor []byte) bool {
	var buf [128]byte
	n, err := f.ReadAt(buf[:len(anchor)], pos-int64(len(anchor)))
	return err == nil && bytes.Equal(buf[:n], anchor)
}
