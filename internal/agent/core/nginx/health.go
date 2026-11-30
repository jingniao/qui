package nginx

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"proxycontrol/internal/agent/core"
)

// settleWindow is how long a freshly started guard must stay alive, listening
// and rejecting before the revision counts as applied. Nginx binds and serves
// within milliseconds; the window catches a child that dies right after start.
const settleWindow = 2 * time.Second

// settle requires the child to survive the window with its listener answering
// and a random SNI rejected.
func settle(ctx context.Context, handle core.ProcessHandle, port int, childLog func() (string, error)) error {
	deadline := time.Now().Add(settleWindow)
	var last error
	for {
		exit := handle.ExitObservation()
		if exit.Exited || exit.Err != nil {
			reason, logErr := childLog()
			err := errors.Join(errors.New("nginx exited during startup"), exit.Err, logErr)
			if reason != "" {
				return fmt.Errorf("%w: %s", err, reason)
			}
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		last = guardHealth(ctx, port)
		if !time.Now().Before(deadline) {
			break
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	if last != nil {
		reason, logErr := childLog()
		last = errors.Join(last, logErr)
		if reason != "" {
			return fmt.Errorf("%w: %s", last, reason)
		}
		return last
	}
	return nil
}

// guardHealth is the guard's own health: the listener answers and a random,
// non-whitelisted SNI receives a TLS alert. A listener failure wraps
// core.ErrListenerUnavailable, so the supervisor waits for consecutive failures.
// The upstream (the CDN handshake target) is deliberately not part of it: a CDN
// outage cannot be repaired by restarting the guard.
func guardHealth(ctx context.Context, port int) error {
	connection, err := net.DialTimeout("tcp", guardAddress(port), 500*time.Millisecond)
	if err != nil {
		return fmt.Errorf("nginx guard listener %s unavailable: %w: %w", guardAddress(port), core.ErrListenerUnavailable, err)
	}
	connection.Close()
	return probeReject(ctx, port)
}

// Health answers the supervisor: the exact child is alive and guardHealth holds.
func (a *Adapter) Health(ctx context.Context) (core.HealthStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	result := core.HealthStatus{CheckedAt: time.Now().UTC()}
	if a.process == nil {
		if err := a.lifecycleReadyLocked(); err != nil {
			return result, err
		}
		return result, errors.New("core is not running")
	}
	if a.process.Detached() {
		return core.HealthStatus{}, core.ErrProcessDetached
	}
	exit := a.process.ExitObservation()
	if exit.Exited {
		return result, errors.Join(errors.New("core exited"), exit.Err, a.finishExitLocked())
	}
	if exit.Err != nil {
		return result, exit.Err
	}
	config, err := decodeNative(a.current.Data)
	if err != nil {
		return result, err
	}
	if err := guardHealth(ctx, config.Port); err != nil {
		return result, err
	}
	result.Healthy = true
	return result, nil
}
