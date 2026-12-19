package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Keep at most two 256 KiB files per role in a private RAM directory.
const logLimit = 256 << 10

type rollingLog struct {
	mu   sync.Mutex
	path string
}

func (l *rollingLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := len(p)
	if n > logLimit {
		p = p[n-logLimit:]
	}
	if info, e := os.Stat(l.path); e == nil && info.Size()+int64(len(p)) > logLimit {
		if err := os.Rename(l.path, l.path+".1"); err != nil {
			return 0, err
		}
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return 0, err
	}
	_, err = f.Write(p)
	closeErr := f.Close()
	if err != nil {
		return 0, err
	}
	return n, closeErr
}

// -guard is deliberately separate from -pair and -check. The supervisor
// re-executes only its own binary. Never store state under a TF mountpoint.
func guard(role string) bool {
	if len(os.Args) < 2 || os.Args[1] != "-guard" {
		return false
	}
	flag := "-bind"
	if role == "speaker" {
		flag = "-host"
	}
	if len(os.Args) < 4 || os.Args[2] != flag || (len(os.Args) != 4 &&
		!(role == "speaker" && len(os.Args) == 5 && os.Args[4] == "-lab")) {
		fmt.Fprintln(os.Stderr, "expected -guard", flag, "IPv4")
		os.Exit(2)
	}
	dir := filepath.Join(os.TempDir(), "nezha-"+role)
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		must(err)
	}
	info, err := os.Lstat(dir)
	must(err)
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		fmt.Fprintln(os.Stderr, "unsafe runtime directory")
		os.Exit(2)
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	must(err)
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		fmt.Fprintln(os.Stderr, "guard already active or lock unavailable")
		os.Exit(2)
	}
	activity := &rollingLog{path: filepath.Join(dir, "service.log")}
	exe, err := os.Executable()
	must(err)
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer cancel()
	pidfile := filepath.Join(dir, "child.pid")
	defer os.Remove(pidfile)
	delays := []time.Duration{5 * time.Second, 15 * time.Second, 60 * time.Second}
	failures := 0
	for ctx.Err() == nil {
		start := time.Now()
		cmd := exec.CommandContext(ctx, exe, os.Args[2:]...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
		cmd.Stdout, cmd.Stderr = activity, activity
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		cmd.WaitDelay = 4 * time.Second
		if err := cmd.Start(); err == nil {
			fmt.Fprintf(activity, "START pid=%d\n", cmd.Process.Pid)
			os.WriteFile(pidfile, []byte(fmt.Sprint(cmd.Process.Pid, "\n")), 0600)
			cmd.Wait()
			os.Remove(pidfile)
		}
		if ctx.Err() != nil {
			return true
		}
		if time.Since(start) >= time.Minute {
			failures = 0
		}
		if failures == len(delays) {
			fmt.Fprintln(activity, "MAINTENANCE repeated early exits; restart guard after repair")
			<-ctx.Done()
			return true
		}
		delay := delays[failures]
		failures++
		fmt.Fprintln(activity, "RESTART", delay)
		select {
		case <-ctx.Done():
			return true
		case <-time.After(delay):
		}
	}
	return true
}
