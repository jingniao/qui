package nginx

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
)

const (
	// upstreamInterval is the period of the handshake-target probe.
	upstreamInterval = 60 * time.Second
	// probeTimeout bounds one probe: dial plus TLS handshake.
	probeTimeout = 10 * time.Second
	// maxProbeError bounds the reported error text (the panel accepts 256).
	maxProbeError = 256
)

// upstreamProber measures each whitelisted route through the guard: the latency
// a Reality handshake pays for its target. Results are reported and alerted by
// the panel; they never change the guard's health and never restart it.
type upstreamProber struct {
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	routes  []desiredstate.GuardRoute
	results map[string]*pb.GuardTargetStatus
}

// startUpstreamLocked (re)starts the probe loop for the running configuration.
// A route that stays keeps its failure count across guard restarts.
func (a *Adapter) startUpstreamLocked(config nativeConfig) {
	a.stopUpstreamLocked()
	interval := a.probeInterval
	if interval <= 0 {
		interval = upstreamInterval
	}
	p := &a.upstream
	p.mu.Lock()
	kept := map[string]*pb.GuardTargetStatus{}
	for _, route := range config.Routes {
		if previous, ok := p.results[route.ServerName]; ok && previous.Target == route.Target {
			kept[route.ServerName] = previous
		}
	}
	p.routes, p.results = append([]desiredstate.GuardRoute(nil), config.Routes...), kept
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	p.cancel, p.done = cancel, done
	p.mu.Unlock()
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			for _, route := range config.Routes {
				latency, err := probeUpstream(ctx, config.Port, route.ServerName)
				if ctx.Err() != nil {
					return
				}
				p.record(route, latency, err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// stopUpstreamLocked stops the probe loop and waits for it; probes honour the
// cancellation, so the wait is short.
func (a *Adapter) stopUpstreamLocked() {
	p := &a.upstream
	p.mu.Lock()
	cancel, done := p.cancel, p.done
	p.cancel, p.done = nil, nil
	p.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (p *upstreamProber) record(route desiredstate.GuardRoute, latency time.Duration, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	status, ok := p.results[route.ServerName]
	if !ok {
		status = &pb.GuardTargetStatus{ServerName: route.ServerName, Target: route.Target}
		p.results[route.ServerName] = status
	}
	status.CheckedAt = timestamppb.Now()
	if err != nil {
		status.ConsecutiveFailures++
		message := err.Error()
		if len(message) > maxProbeError {
			message = message[:maxProbeError]
		}
		status.LastError = message
		return
	}
	status.ConsecutiveFailures, status.LastError = 0, ""
	status.LatencyMs = uint32(max(latency.Milliseconds(), 1))
}

// GuardTargets is the latest probe snapshot in route order. A route not yet
// probed is absent rather than reported as a success.
func (a *Adapter) GuardTargets() []*pb.GuardTargetStatus {
	p := &a.upstream
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancel == nil {
		return nil
	}
	var targets []*pb.GuardTargetStatus
	for _, route := range p.routes {
		if status, ok := p.results[route.ServerName]; ok {
			targets = append(targets, proto.Clone(status).(*pb.GuardTargetStatus))
		}
	}
	return targets
}

// probeUpstream sends a TLS 1.3 ClientHello naming serverName through the guard
// and measures the time until the handshake completes. The certificate is not
// verified: REALITY needs a TLS 1.3 answer from the target, not a CA chain the
// node may not even have installed.
func probeUpstream(ctx context.Context, port int, serverName string) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	started := time.Now()
	connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", guardAddress(port))
	if err != nil {
		return 0, err
	}
	client := tls.Client(connection, &tls.Config{ServerName: serverName, InsecureSkipVerify: true, MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13}) // #nosec G402 -- latency probe of the Reality target, see above.
	defer client.Close()
	if err := client.HandshakeContext(ctx); err != nil {
		return 0, err
	}
	return time.Since(started), nil
}

// probeReject checks that a name outside the whitelist receives a TLS alert
// from the reject listener. A completed handshake means the guard passes names
// it must refuse; any other failure means it is not answering as configured.
func probeReject(ctx context.Context, port int) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	label := make([]byte, 8)
	if _, err := rand.Read(label); err != nil {
		return err
	}
	connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", guardAddress(port))
	if err != nil {
		return err
	}
	client := tls.Client(connection, &tls.Config{ServerName: hex.EncodeToString(label) + ".invalid", InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}) // #nosec G402 -- the handshake is expected to be refused.
	defer client.Close()
	err = client.HandshakeContext(ctx)
	if err == nil {
		return errors.New("nginx guard accepted a non-whitelisted server name")
	}
	if !remoteAlert(err) {
		return errors.Join(errors.New("nginx guard did not reject a non-whitelisted server name with a TLS alert"), err)
	}
	return nil
}

// remoteAlert reports a TLS alert received from the peer. Over TCP crypto/tls
// returns it as a net.OpError with Op "remote error" (tls.AlertError is the
// QUIC form only).
func remoteAlert(err error) bool {
	var operation *net.OpError
	return errors.As(err, &operation) && operation.Op == "remote error"
}
