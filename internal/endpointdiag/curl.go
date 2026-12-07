package endpointdiag

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Technik12345/kurcl/internal/node"
)

const (
	curlReportMarker = "KURCL_ENDPOINTDIAG "
	curlReportLimit  = 256 * 1024
)

// runAttempt executes one pinned address/scheme attempt. It returns the
// structured attempt, an emit-callback error, or a process-start error.
func (r *Runner) runAttempt(parent context.Context, nodeID node.ID, website, address string, scheme Scheme, port int, budget *transcriptBudget, emit func(Event) error) (Attempt, error, error) {
	started := time.Now()
	attempt := Attempt{Scheme: scheme, Address: address, Port: port}

	attemptCtx, cancel := context.WithTimeout(parent, r.cfg.limits.AttemptTimeout)
	defer cancel()

	cmd := exec.CommandContext(attemptCtx, r.cfg.curlPath, r.curlArguments(website, address, scheme, port)...)
	cmd.Env = curlEnvironment()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err == nil {
			return nil
		}
		return cmd.Process.Kill()
	}

	stderr, err := cmd.StderrPipe()
	if err != nil {
		return attempt, nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return attempt, nil, err
	}
	if err := cmd.Start(); err != nil {
		return attempt, nil, err
	}

	sanitizer := &sanitizer{}
	lastStage := StageResolve
	var streamStatus *int
	var emitErr error
	canceled := false
	stop := func() {
		if canceled {
			return
		}
		canceled = true
		cancel()
	}

	streamPipe(stderr, func(chunk []byte) {
		if emitErr != nil {
			return
		}
		text := string(sanitizer.Write(chunk))
		if text == "" {
			return
		}
		lastStage = classifyStage(text, lastStage)
		var lineStatus *int
		if code, ok := parseStatusCode(text); ok {
			lastStage = StageResponse
			streamStatus = intPtr(code)
			lineStatus = intPtr(code)
		}
		out, ok := budget.consume(text)
		if !ok {
			return
		}
		if err := emitEvent(emit, Event{
			NodeID:  nodeID,
			Scheme:  scheme,
			Stage:   lastStage,
			Address: address,
			Port:    port,
			Text:    out,
			Elapsed: time.Since(started),
			Status:  lineStatus,
		}); err != nil {
			emitErr = err
			stop()
		}
	})

	stdoutBytes, _ := io.ReadAll(io.LimitReader(stdout, curlReportLimit))
	waitErr := cmd.Wait()
	sanitizer.Flush()
	attempt.Truncated = budget.truncated

	if budget.truncated && !budget.noticeSent {
		budget.noticeSent = true
		if emitErr == nil {
			if err := emitEvent(emit, Event{
				NodeID:  nodeID,
				Scheme:  scheme,
				Stage:   StageResponse,
				Address: address,
				Port:    port,
				Text:    fmt.Sprintf("transcript truncated at %d bytes", budget.max),
				Elapsed: time.Since(started),
			}); err != nil {
				emitErr = err
			}
		}
	}

	attempt.Elapsed = time.Since(started)
	if emitErr != nil {
		attempt.Outcome = lastStage
		attempt.Error = "canceled after emit failure"
		return attempt, emitErr, nil
	}

	report, validReport := parseCurlReport(stdoutBytes)
	if validReport {
		attempt.ExitCode = report.ExitCode
		attempt.NameLookup = secondsToDuration(report.TimeNameLookup)
		attempt.Connect = secondsToDuration(report.TimeConnect)
		attempt.TLSHandshake = secondsToDuration(report.TimeAppconnect)
		attempt.FirstByte = secondsToDuration(report.TimeStartTransfer)
		attempt.Error = sanitizeLine(report.ErrMsg)
		if report.HTTPCode > 0 {
			attempt.Status = intPtr(report.HTTPCode)
		}
		if report.ExitCode == 28 {
			attempt.TimedOut = true
		}
	} else if exitErr, ok := waitErr.(*exec.ExitError); ok {
		attempt.ExitCode = exitErr.ExitCode()
	}
	if attempt.Status == nil && streamStatus != nil {
		attempt.Status = intPtr(*streamStatus)
	}

	attempt.Canceled = errors.Is(parent.Err(), context.Canceled)
	if !attempt.Canceled && errors.Is(attemptCtx.Err(), context.DeadlineExceeded) {
		attempt.TimedOut = true
	}

	if attempt.Status != nil {
		attempt.Outcome = StageComplete
	} else if validReport {
		attempt.Outcome = outcomeFor(report, scheme)
	} else {
		attempt.Outcome = lastStage
		if attempt.Outcome == StageComplete {
			attempt.Outcome = StageRequest
		}
	}
	if attempt.Outcome == StageComplete && attempt.Status == nil {
		attempt.Outcome = StageRequest
	}
	if attempt.Canceled {
		attempt.Error = "canceled"
	} else if attempt.TimedOut && attempt.Error == "" {
		attempt.Error = "attempt timed out"
	} else if !validReport && attempt.Error == "" && waitErr != nil {
		attempt.Error = sanitizeLine(waitErr.Error())
	}

	if err := emitEvent(emit, Event{
		NodeID:  nodeID,
		Scheme:  scheme,
		Stage:   attempt.Outcome,
		Address: address,
		Port:    port,
		Elapsed: attempt.Elapsed,
		Status:  attempt.Status,
	}); err != nil {
		return attempt, err, nil
	}
	return attempt, nil, nil
}

func (r *Runner) curlArguments(website, address string, scheme Scheme, port int) []string {
	url := fmt.Sprintf("%s://%s:%d/", scheme, bracketHost(website), port)
	resolve := fmt.Sprintf("%s:%d:%s", bracketHost(website), port, bracketHost(address))
	timeout := formatSeconds(r.cfg.limits.AttemptTimeout)
	args := []string{
		// -q must be the first argument: it disables every curl config file.
		"-q",
		"--verbose",
		"--no-progress-meter",
		"--globoff",
		"--path-as-is",
		"--max-redirs", "0",
		"--noproxy", "*",
		"--proto", "=" + string(scheme),
		"--proto-redir", "=" + string(scheme),
		"--max-time", timeout,
		"--connect-timeout", timeout,
		"--resolve", resolve,
		"--output", "/dev/null",
	}
	if r.cfg.caFile != "" {
		args = append(args, "--cacert", r.cfg.caFile)
	}
	args = append(args,
		"--write-out", "\n"+curlReportMarker+"%{json}\n",
		"--url", url,
	)
	return args
}

func curlEnvironment() []string {
	// Explicit allowlist: no HOME, curl config, proxy, credential or locale
	// inheritance from the daemon environment.
	return []string{
		"PATH=/usr/bin:/bin",
		"LC_ALL=C",
		"LANG=C",
	}
}

func bracketHost(host string) string {
	if addr, err := netip.ParseAddr(host); err == nil && addr.Is6() {
		return "[" + host + "]"
	}
	return host
}

func formatSeconds(d time.Duration) string {
	return strconv.FormatFloat(d.Seconds(), 'f', 3, 64)
}

func streamPipe(reader io.Reader, onChunk func([]byte)) {
	buffered := bufio.NewReaderSize(reader, 32*1024)
	for {
		chunk, err := buffered.ReadSlice('\n')
		if len(chunk) > 0 {
			onChunk(chunk)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			return
		}
	}
}

type curlReport struct {
	HTTPCode          int     `json:"http_code"`
	ExitCode          int     `json:"exitcode"`
	ErrMsg            string  `json:"errormsg"`
	TimeNameLookup    float64 `json:"time_namelookup"`
	TimeConnect       float64 `json:"time_connect"`
	TimeAppconnect    float64 `json:"time_appconnect"`
	TimeStartTransfer float64 `json:"time_starttransfer"`
	Scheme            string  `json:"scheme"`
	SSLVerifyResult   int     `json:"ssl_verify_result"`
	RemoteIP          string  `json:"remote_ip"`
	RemotePort        int     `json:"remote_port"`
	HTTPVersion       string  `json:"http_version"`
	NumRedirects      int     `json:"num_redirects"`
}

func parseCurlReport(stdout []byte) (curlReport, bool) {
	text := string(stdout)
	index := strings.LastIndex(text, curlReportMarker)
	if index < 0 {
		return curlReport{}, false
	}
	payload := strings.TrimSpace(text[index+len(curlReportMarker):])
	if newline := strings.IndexByte(payload, '\n'); newline >= 0 {
		payload = payload[:newline]
	}
	if payload == "" {
		return curlReport{}, false
	}
	var report curlReport
	if err := json.Unmarshal([]byte(payload), &report); err != nil {
		return curlReport{}, false
	}
	return report, true
}

func classifyStage(text string, current Stage) Stage {
	line := strings.TrimSpace(text)
	switch {
	case strings.HasPrefix(line, "> "), strings.Contains(line, "Request completely sent"):
		return StageRequest
	case strings.HasPrefix(line, "< "):
		return StageResponse
	case strings.Contains(line, "Trying "),
		strings.Contains(line, "Established connection"),
		strings.Contains(line, "Connected to "):
		return StageTCP
	case strings.Contains(line, "TLS"),
		strings.Contains(line, "SSL"),
		strings.Contains(line, "ALPN"),
		strings.Contains(line, "Server certificate"),
		strings.Contains(line, "subject:"),
		strings.Contains(line, "issuer:"):
		return StageTLS
	case strings.HasPrefix(line, "* [DNS]"),
		strings.Contains(line, "Hostname"),
		strings.Contains(line, "was resolved"),
		strings.Contains(line, "DNS cache"):
		return StageResolve
	case strings.HasPrefix(line, "* HTTP"):
		return StageResponse
	default:
		return current
	}
}

func parseStatusCode(text string) (int, bool) {
	line := strings.TrimSpace(text)
	if !strings.HasPrefix(line, "< HTTP/") {
		return 0, false
	}
	fields := strings.Fields(line)
	for i, field := range fields {
		if !strings.HasPrefix(field, "HTTP/") || i+1 >= len(fields) {
			continue
		}
		code, err := strconv.Atoi(fields[i+1])
		if err == nil && code >= 100 && code <= 999 {
			return code, true
		}
	}
	return 0, false
}

func outcomeFor(report curlReport, scheme Scheme) Stage {
	if report.HTTPCode > 0 {
		return StageComplete
	}
	switch report.ExitCode {
	case 6:
		return StageResolve
	case 7:
		return StageTCP
	case 28:
		if report.TimeConnect <= 0 {
			return StageTCP
		}
		if scheme == SchemeHTTPS && report.TimeAppconnect <= 0 {
			return StageTLS
		}
		if report.TimeStartTransfer <= 0 {
			return StageRequest
		}
		return StageResponse
	case 35, 51, 53, 54, 58, 59, 60, 64, 66, 77, 80, 82, 83, 90, 91:
		return StageTLS
	case 52, 55, 56, 92:
		return StageResponse
	}
	if report.TimeConnect <= 0 {
		return StageTCP
	}
	if scheme == SchemeHTTPS && report.TimeAppconnect <= 0 {
		return StageTLS
	}
	if report.TimeStartTransfer <= 0 {
		return StageRequest
	}
	return StageResponse
}

func secondsToDuration(seconds float64) time.Duration {
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds * float64(time.Second))
}

func sanitizeLine(text string) string {
	var sanitizer sanitizer
	out := sanitizer.Write([]byte(text))
	sanitizer.Flush()
	return truncateUTF8(strings.TrimSpace(string(out)), 512)
}

// systemResolver uses the operating system resolver.
type systemResolver struct{}

func (systemResolver) LookupIP(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// discoverCurl resolves curl once from controlled system paths, never from
// writable working directories or a user/provider supplied command string.
func discoverCurl() string {
	for _, path := range []string{"/usr/bin/curl", "/bin/curl"} {
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return path
		}
	}
	return ""
}
