package supervisor

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

type exitInfo struct {
	code    int
	message string
}

type process struct {
	cmd  *exec.Cmd
	pid  int
	done chan exitInfo
	wg   sync.WaitGroup
}

func startProcess(cfg Config, emit func(OutputLine)) (*process, error) {
	cmd := exec.Command(cfg.Path, cfg.Args...)
	cmd.Dir = cfg.Dir
	if len(cfg.Env) > 0 {
		cmd.Env = append(os.Environ(), cfg.Env...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start: %w", err)
	}

	p := &process{cmd: cmd, pid: cmd.Process.Pid, done: make(chan exitInfo, 1)}
	p.wg.Add(2)
	go p.scan(stdout, StreamStdout, cfg, emit)
	go p.scan(stderr, StreamStderr, cfg, emit)
	go func() {
		// StdoutPipe/StderrPipe require all reads to finish before Wait; the
		// scanners reach EOF when the child exits and closes its descriptors.
		p.wg.Wait()
		err := cmd.Wait()
		info := exitInfo{code: 0}
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				info.code = exitErr.ExitCode()
				if info.code < 0 {
					info.code = 128 + signalNumber(exitErr)
				}
				info.message = err.Error()
			} else {
				info.code = -1
				info.message = err.Error()
			}
		}
		p.done <- info
		close(p.done)
	}()
	return p, nil
}

func (p *process) scan(r io.Reader, stream Stream, cfg Config, emit func(OutputLine)) {
	defer p.wg.Done()
	readLines(r, func(line string) {
		line = cfg.Redact(line)
		line = truncateUTF8(line, cfg.MaxLineBytes)
		emit(OutputLine{At: time.Now(), Stream: stream, Line: line})
	})
}

func (p *process) terminate(timeout time.Duration) {
	if p == nil || p.pid <= 0 {
		return
	}
	select {
	case <-p.done:
		return
	default:
	}
	_ = killGroup(p.pid, false)
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-p.done:
		return
	case <-timer.C:
	}
	_ = killGroup(p.pid, true)
	<-p.done
}

func killGroup(pid int, hard bool) error {
	signal := syscall.SIGTERM
	if hard {
		signal = syscall.SIGKILL
	}
	if err := syscall.Kill(-pid, signal); err == nil {
		return nil
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return proc.Signal(signal)
}

func signalNumber(err *exec.ExitError) int {
	if status, ok := err.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return int(status.Signal())
	}
	return 0
}

func readLines(r io.Reader, emit func(string)) {
	reader := bufio.NewReaderSize(r, 4096)
	var line []byte
	hadData := false
	for {
		b, err := reader.ReadByte()
		if err != nil {
			if hadData {
				emit(string(line))
			}
			return
		}
		hadData = true
		if b == '\n' {
			if n := len(line); n > 0 && line[n-1] == '\r' {
				line = line[:n-1]
			}
			emit(string(line))
			line = line[:0]
			hadData = false
			continue
		}
		if len(line) < 64*1024 {
			line = append(line, b)
		}
	}
}

func truncateUTF8(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8Start(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	return s
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
