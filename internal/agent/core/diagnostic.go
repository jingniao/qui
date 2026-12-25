package core

import (
	"errors"
	"os/exec"
	"proxycontrol/pkg/contracts/applydiag"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Capture only the startup window. Never write raw output into an error,
// a receipt or a log. Keep draining after startup without retaining traffic.
type StartupOutput struct {
	mu     sync.Mutex
	closed bool
	tail   []byte
}

func (w *StartupOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return len(p), nil
	}
	const limit = 16384
	n := len(p)
	if n >= limit {
		w.tail = w.tail[:0]
		p = p[n-limit:]
	}
	if excess := len(w.tail) + len(p) - limit; excess > 0 {
		w.tail = w.tail[:copy(w.tail, w.tail[excess:])]
	}
	w.tail = append(w.tail, p...)
	return n, nil
}

type diagnosticError struct {
	error
	detail applydiag.Detail
}

func (e *diagnosticError) Unwrap() error { return e.error }

func (w *StartupOutput) Finish(name string, err error) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	defer func() { clear(w.tail); w.tail = nil }()
	if err == nil {
		return nil
	}
	d := parseDiagnostic(string(w.tail) + "\n" + err.Error())
	d.Core = name
	return &diagnosticError{err, d}
}

var (
	socketPattern  = regexp.MustCompile(`(?i)\b(listen|dial|bind|failed to listen on)\s+(tcp[46]?|udp[46]?)[ :]+(?:\[[0-9a-f:]+\]|[0-9.]*|localhost):([0-9]{1,5})\b`)
	linePattern    = regexp.MustCompile(`(?i)\bline[: ]+([0-9]{1,7})[, ]+column[: ]+([0-9]{1,7})`)
	sectionPattern = regexp.MustCompile(`\b(inbounds|outbounds|endpoints|services)\[([0-9]{1,5})\]`)
)

func parseDiagnostic(message string) applydiag.Detail {
	var d applydiag.Detail
	text := strings.ToLower(message)
	for _, h := range []struct{ match, reason string }{
		{"address already in use", "port_busy"}, {"cannot assign requested address", "bind_address"},
		{"permission denied", "permission"}, {"operation not permitted", "not_permitted"},
		{"no space left on device", "disk_full"}, {"too many open files", "files"},
		{"no such file or directory", "missing_file"}, {"executable file not found", "executable"},
		{"connection refused", "refused"}, {"no such host", "dns"}, {"network is unreachable", "unreachable"},
		{"certificate has expired", "expired"}, {"unknown authority", "authority"},
		{"failed to load certificate", "certificate"}, {"unknown field", "field"}, {"invalid character", "syntax"},
		{"context deadline exceeded", "timeout"}, {"i/o timeout", "timeout"}, {"timed out", "timeout"},
		{"stopped during startup", "early_exit"}, {"stopped during health check", "early_exit"},
	} {
		if strings.Contains(text, h.match) {
			d.Reason = h.reason
			break
		}
	}
	if strings.Contains(text, "unknown config id:") {
		switch {
		case strings.Contains(text, "failed to load inbound detour config for protocol"):
			d.Reason = "unknown_inbound_protocol"
		case strings.Contains(text, "failed to load outbound detour config for protocol"):
			d.Reason = "unknown_outbound_protocol"
		default:
			d.Reason = "unknown_config_id"
		}
	}
	if m := socketPattern.FindStringSubmatch(text); m != nil {
		if port, err := strconv.ParseUint(m[3], 10, 16); err == nil {
			d.Port = uint16(port)
			d.Network = m[2]
		}
	}
	if m := linePattern.FindStringSubmatch(text); m != nil {
		d.Line, _ = strconv.Atoi(m[1])
		d.Column, _ = strconv.Atoi(m[2])
	}
	if m := sectionPattern.FindStringSubmatch(text); m != nil {
		d.Section = m[1]
		d.Index, _ = strconv.Atoi(m[2])
	}
	return d
}

func FailureDetail(applied ApplyResult, err error) applydiag.Detail {
	text := applied.Message
	if err != nil {
		text += "\n" + err.Error()
	}
	var native *diagnosticError
	var d applydiag.Detail
	if errors.As(err, &native) {
		d = native.detail
	} else {
		d = parseDiagnostic(text)
	}
	if d.Core == "" {
		d.Core = applied.FailureCore
	}
	if d.Core == "" {
		for _, name := range []string{"xray", "sing-box", "gost", "nginx"} {
			if strings.HasPrefix(text, name+" validation:") || strings.HasPrefix(text, name+" render:") {
				d.Core = name
				break
			}
		}
	}
	d.Stage = applied.FailureStage
	if d.Stage == "" {
		d.Stage = applied.Code
	}
	// A conflicting listener can answer the probe before the candidate exits.
	// Its explicit bind error identifies the failing operation.
	if d.Stage == "start_failed" && (d.Reason == "port_busy" || d.Reason == "bind_address") {
		d.Stage = "bind"
	} else if strings.Contains(text, "health check timed out") || strings.Contains(text, "stopped during health check") || strings.Contains(text, "stopped during startup health") {
		d.Stage = "health"
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.Exited() {
		d.Exit = exit.ExitCode()
	}
	return d
}
