package singbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"proxycontrol/internal/agent/collector"
	"proxycontrol/internal/agent/core"
	"proxycontrol/internal/agent/core/scheduling"
	"proxycontrol/internal/agent/gate"
	"proxycontrol/internal/agent/observer"
	"proxycontrol/internal/agent/rulesets"
	"proxycontrol/internal/platform/id"
	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
	"proxycontrol/pkg/contracts/scheduler"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var ErrTelemetryUnavailable = errors.New("sing-box native account/connection telemetry has not been adapted for this build")

type Adapter struct {
	Ports                  *core.PortAllocator
	startedAt              time.Time
	connectionObserver     observer.Store
	deviceGate             gate.Lease
	sourceWriter           *collector.SingboxWriter
	outputTail             runtimeTail
	unavailableConnections map[string]string
	gateFailed             bool
	Path, Directory        string
	// RuleSets downloads the native rule set files; nil uses the defaults.
	RuleSets               *rulesets.Fetcher
	NodeID                 string
	Now                    func() time.Time
	mu                     sync.Mutex
	hooks                  core.RuntimeHooks
	statsPort              int
	userStatsPort          int
	v2rayAPI               bool
	counterSources         core.CounterSources
	statsSecret            string
	statsEpoch             string
	nodeTotals             nodeTotals
	nodeUpload             uint64
	nodeDownload           uint64
	statsChecked           bool
	nativeClashAPI         bool
	nativeWireGuard        bool
	nativeWireGuardInbound bool
	nativeServerSettings   desiredstate.CoreSettingsCapability
	probePorts             map[string]int
	outboundHealth         map[string]scheduler.Health
	process                core.ProcessHandle
	runtimeMaterial        *core.RuntimeMaterial
	handoverPrepared       bool
	detached               bool
	adopting               bool
	stopPending            bool
	marker                 core.RunMarker
	current                core.RenderedConfig
	history                map[int64]core.RenderedConfig
}

func (a *Adapter) Name() string { return "sing-box" }
func (a *Adapter) ConfigureRuntime(hooks core.RuntimeHooks) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.hooks = hooks
}
func (a *Adapter) DetectCapabilities(ctx context.Context) (*pb.Capabilities, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	capabilities, err := detect(ctx, a.Path)
	if err == nil {
		a.applyUpstreamCapabilities(capabilities)
	}
	return capabilities, err
}

// applyUpstreamCapabilities records the upstream facts the renderer reads from
// this adapter. The official core reports the Clash API and the WireGuard
// protocols; every fork-only feature is gone (plan D1, D4).
func (a *Adapter) applyUpstreamCapabilities(capabilities *pb.Capabilities) {
	a.statsChecked = true
	a.nativeClashAPI = SupportsClashAPI(capabilities)
	a.v2rayAPI = SupportsV2rayAPI(capabilities)
	a.nativeWireGuard = hasWireGuardOutbound(capabilities)
	a.nativeWireGuardInbound = hasWireGuardInbound(capabilities)
	a.nativeServerSettings = desiredstate.CoreSettingsCapability{Core: "sing-box", Version: capabilities.ServerSettingsContractVersion, CertificateFiles: capabilities.TlsCertificateFilesSupported}
	for _, combination := range capabilities.ServerSettingsCombinations {
		a.nativeServerSettings.Combinations = append(a.nativeServerSettings.Combinations, desiredstate.SettingsCombination{Protocol: combination.Protocol, Direction: combination.Direction, Security: combination.Security, Transport: combination.Transport, Flow: combination.Flow})
	}
}
func (a *Adapter) Render(ctx context.Context, state desiredstate.State) (core.RenderedConfig, error) {
	for _, in := range state.Inbounds {
		if in.Core != "" && in.Core != "sing-box" {
			return core.RenderedConfig{}, errors.New("inbound assigned to another core")
		}
	}
	if err := state.Validate(); err != nil {
		return core.RenderedConfig{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	options := renderOptions{access: a.hooks.AccessSink != nil}
	if err := a.detectStatsLocked(ctx); err != nil {
		return core.RenderedConfig{}, err
	}
	for _, inbound := range state.Inbounds {
		if err := desiredstate.RequireInboundServerSettings("sing-box", a.nativeServerSettings, inbound.Protocol, inbound.Settings); err != nil {
			return core.RenderedConfig{}, err
		}
	}
	for _, outbound := range state.Outbounds {
		if err := desiredstate.RequireOutboundSettings("sing-box", a.nativeServerSettings, outbound.Protocol, outbound.Settings); err != nil {
			return core.RenderedConfig{}, err
		}
	}
	options.wireGuardOutbound = a.nativeWireGuard
	options.wireGuardInbound = a.nativeWireGuardInbound
	if a.hooks.EnableStats {
		if a.v2rayAPI {
			if a.userStatsPort == 0 {
				port, err := a.privatePortLocked(state)
				if err != nil {
					return core.RenderedConfig{}, err
				}
				a.userStatsPort = port
			}
			options.userStatsPort = a.userStatsPort
		}
		if a.nativeClashAPI {
			if a.statsPort == 0 {
				port, err := a.privatePortLocked(state)
				if err != nil {
					return core.RenderedConfig{}, err
				}
				a.statsPort = port
			}
			if a.statsSecret == "" {
				secret, err := NewStatsSecret()
				if err != nil {
					return core.RenderedConfig{}, err
				}
				a.statsSecret = secret
			}
			options.statsPort = a.statsPort
			options.statsSecret = a.statsSecret
		}
	}
	at := time.Now().UTC()
	if a.Now != nil {
		at = a.Now()
	}
	scheduled, _, err := scheduling.State(state)
	if err != nil {
		return core.RenderedConfig{}, err
	}
	probes, err := core.GroupProbes(scheduled)
	if err != nil {
		return core.RenderedConfig{}, err
	}
	if a.probePorts == nil {
		a.probePorts = map[string]int{}
	}
	options.probePorts = map[string]int{}
	options.health = map[string]scheduler.Health{}
	options.probeFingerprints = map[string]string{}
	for _, probe := range probes {
		id := probe.Key()
		if a.probePorts[id] == 0 {
			port, err := a.privatePortLocked(state)
			if err != nil {
				return core.RenderedConfig{}, err
			}
			a.probePorts[id] = port
		}
		options.probePorts[id] = a.probePorts[id]
		fingerprint, err := core.ProbeFingerprint(scheduled, probe)
		if err != nil {
			return core.RenderedConfig{}, err
		}
		options.probeFingerprints[id] = fingerprint
		if a.current.ProbeFingerprints[id] == fingerprint {
			if health, ok := a.outboundHealth[id]; ok {
				options.health[id] = health
			}
		}
	}
	if a.Ports != nil {
		options.privatePorts = a.Ports.Ports()
	} else {
		if a.statsPort != 0 {
			options.privatePorts = append(options.privatePorts, a.statsPort)
		}
		if a.userStatsPort != 0 {
			options.privatePorts = append(options.privatePorts, a.userStatsPort)
		}
		for _, port := range a.probePorts {
			options.privatePorts = append(options.privatePorts, port)
		}
		sort.Ints(options.privatePorts)
	}
	if a.Directory != "" {
		if absolute, err := filepath.Abs(rulesets.Dir(a.Directory)); err == nil {
			options.ruleSetDirectory = absolute
		}
	}
	return renderWithOptions(ctx, state, at, options)
}

// privatePortLocked asks the OS for a free loopback port, excluding listeners
// reserved by this render but not yet started. Apply still validates and rolls
// back if another process takes the port between rendering and core startup.
func (a *Adapter) privatePortLocked(state desiredstate.State) (int, error) {
	if a.Ports != nil {
		return a.Ports.Allocate()
	}
	for attempt := 0; attempt < 32; attempt++ {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		port := listener.Addr().(*net.TCPAddr).Port
		listener.Close()
		used := port == a.statsPort || port == a.userStatsPort
		for _, entry := range state.Inbounds {
			used = used || entry.Enabled && entry.Port == port
		}
		for _, reserved := range a.probePorts {
			used = used || reserved == port
		}
		if !used {
			return port, nil
		}
	}
	return 0, errors.New("no free private statistics port")
}

func (a *Adapter) detectStatsLocked(ctx context.Context) error {
	if a.statsChecked {
		return nil
	}
	capabilities, err := detect(ctx, a.Path)
	if err == nil {
		a.applyUpstreamCapabilities(capabilities)
	}
	return err
}

// SupportsAccountTelemetry reports the detected native API capability. Builds
// without with_v2ray_api keep per-user usage unknown (D5).
func (a *Adapter) SupportsAccountTelemetry() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.v2rayAPI
}

func (a *Adapter) Validate(ctx context.Context, configuration core.RenderedConfig) error {
	if len(configuration.Data) == 0 || len(configuration.Data) > 2<<20 {
		return errors.New("sing-box rendered configuration exceeds limits")
	}
	if err := os.MkdirAll(a.Directory, 0700); err != nil {
		return err
	}
	path, err := writeConfiguration(a.Directory, ".validate-", configuration.Data)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	executable, err := exec.LookPath(a.Path)
	if err != nil {
		return err
	}
	timeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	command := exec.CommandContext(timeout, executable, "check", "-c", path)
	output := new(core.StartupOutput)
	command.Stdout, command.Stderr = output, output
	if err := output.Finish("sing-box", command.Run()); err != nil {
		return core.NativeValidationError(timeout, fmt.Errorf("sing-box native configuration validation failed: %w", err))
	}
	return nil
}

func (a *Adapter) Apply(ctx context.Context, configuration core.RenderedConfig) (core.ApplyResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	result := core.ApplyResult{Revision: configuration.Revision}
	if err := a.lifecycleReadyLocked(); err != nil {
		result.Code = "core_lifecycle_unconfirmed"
		return result, err
	}
	if err := a.Validate(ctx, configuration); err != nil {
		result.Code = "validation_failed"
		return result, err
	}
	previous := a.current
	if err := applySwitch(ctx, previous, configuration, &result, a.stopLocked, a.startLocked); err != nil {
		return result, err
	}
	if a.history == nil {
		a.history = map[int64]core.RenderedConfig{}
	}
	a.history[configuration.Revision] = configuration
	result.Success = true
	result.Code = "success"
	return result, nil
}

// applySwitch stops the running core and starts the candidate configuration.
// Every error path that runs after a successful stop restarts the previous
// revision when one exists, or reports rollback_failed, so a failed apply never
// leaves the node without a core. stop and start are parameters so the
// sequence can be exercised without a real core process.
func applySwitch(ctx context.Context, previous, configuration core.RenderedConfig, result *core.ApplyResult, stop func() error, start func(context.Context, core.RenderedConfig) error) error {
	if err := stop(); err != nil {
		result.Code = "stop_failed"
		return err
	}
	if err := start(ctx, configuration); err != nil {
		result.Code = "start_failed"
		restoreErr := rulesets.RestoreBeforeRestart(ctx)
		if restoreErr != nil {
			result.Code = "rollback_failed"
		}
		if previous.Revision > 0 {
			rollbackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			rollbackErr := start(rollbackCtx, previous)
			cancel()
			if rollbackErr != nil {
				result.Code = "rollback_failed"
				return errors.Join(err, restoreErr, rollbackErr)
			}
			result.RolledBack = true
		}
		return errors.Join(err, restoreErr)
	}
	return nil
}

func (a *Adapter) startLocked(ctx context.Context, configuration core.RenderedConfig) (resultErr error) {
	if a.stopPending {
		return core.ErrCoreStopUnconfirmed
	}
	if err := a.lifecycleReadyLocked(); err != nil {
		return err
	}
	executable, err := exec.LookPath(a.Path)
	if err != nil {
		return err
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		return err
	}
	epoch, err := id.New()
	if err != nil {
		return err
	}
	configData := configuration.Data
	path, err := writeConfiguration(a.Directory, ".running-", configData)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	command := exec.Command(executable, "run", "--disable-color", "-c", path)
	command.Env = core.CoreEnvironment()
	command.SysProcAttr = core.CoreProcessAttributes()
	if err := a.claimRuntimeLocked(ctx, configuration, epoch, executable, command); err != nil {
		return errors.Join(err, a.discardUnstartedRuntimeLocked())
	}
	if err := a.openOutputLocked(command, configuration); err != nil {
		return errors.Join(err, a.runMarker().Abandon(), a.discardUnstartedRuntimeLocked())
	}
	outputOpen := true
	defer func() {
		if outputOpen {
			resultErr = errors.Join(resultErr, closeCommandOutput(command))
		}
	}()
	output := new(core.StartupOutput)
	command.Stderr = output
	defer func() { resultErr = output.Finish("sing-box", resultErr) }()
	if err := command.Start(); err != nil {
		return errors.Join(err, a.closeOutputLocked(), a.runMarker().Abandon(), a.discardUnstartedRuntimeLocked())
	}
	a.startedAt = time.Now().UTC()
	if err := a.runMarker().Bind(command.Process.Pid); err != nil {
		return errors.Join(err, a.reapUnboundLocked(command))
	}
	handle, err := core.NewChildProcessHandle(command, *a.marker.Run)
	if err != nil {
		return errors.Join(err, a.reapUnboundLocked(command))
	}
	a.process, a.marker.Handle = handle, handle
	accepted := false
	defer func() {
		if !accepted {
			resultErr = errors.Join(resultErr, a.forceStopLocked())
		}
	}()
	outputOpen = false
	if err := closeCommandOutput(command); err != nil {
		return err
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if exit := handle.ExitObservation(); exit.Exited || exit.Err != nil {
			return errors.Join(errors.New("sing-box stopped during startup"), exit.Err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if configurationHealth(configuration, handle.Identity().PID) == nil {
			timer := time.NewTimer(150 * time.Millisecond)
			select {
			case <-handle.Done():
				timer.Stop()
				return errors.Join(errors.New("sing-box stopped during startup health"), handle.ExitObservation().Err)
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
			for id := range a.outboundHealth {
				if a.current.ProbeFingerprints[id] != configuration.ProbeFingerprints[id] {
					delete(a.outboundHealth, id)
				}
			}
			a.current = configuration
			a.statsEpoch = epoch
			a.deviceGate.Clear()
			a.unavailableConnections = nil
			if err := a.activateRuntimeLocked(); err != nil {
				return err
			}
			if err := a.handoverAliveLocked(); err != nil {
				return err
			}
			accepted = true
			return nil
		}
		timer := time.NewTimer(40 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return errors.New("sing-box health check timed out")
}

func (a *Adapter) stopLocked() error {
	if a.process == nil {
		return a.lifecycleReadyLocked()
	}
	if a.process.Detached() {
		return core.ErrProcessDetached
	}
	if exit := a.process.ExitObservation(); exit.Exited {
		return a.finishExitLocked()
	} else if exit.Err != nil {
		return exit.Err
	}
	if err := a.finalTrafficSampleLocked(); err != nil {
		return err
	}
	if err := a.forceStopLocked(); err != nil {
		return err
	}
	return nil
}

func (a *Adapter) finalTrafficSampleLocked() error {
	if a.hooks.TrafficSink != nil && (a.current.StatsEndpoint != "" || a.current.UserStatsEndpoint != "") {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := a.sampleCountersLocked(ctx)
		if err == nil {
			err = a.persistSampleRuntimeLocked()
		}
		cancel()
		if err != nil {
			return fmt.Errorf("final traffic sample could not be persisted: %w", err)
		}
	}
	return nil
}

func (a *Adapter) forceStopLocked() error {
	a.handoverPrepared = false
	if a.process == nil {
		return a.lifecycleReadyLocked()
	}
	ctx, cancel := context.WithTimeout(context.Background(), core.StopReapTimeout)
	defer cancel()
	if err := a.process.Stop(ctx); err != nil {
		a.stopPending = true
		return err
	}
	return a.finishExitLocked()
}

// UnconfirmedStop reports that the last forced stop could not confirm the exact
// child's exit, or that a durable marker still names an unproven child. It
// observes the durable marker rather than trusting the in-memory cache.
func (a *Adapter) UnconfirmedStop() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopPending {
		return true
	}
	observation, err := a.runMarker().Observe(a.runningChildLocked())
	return err != nil || observation == core.CoreRunBlocked
}
func (a *Adapter) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.closeLocked()
}

func (a *Adapter) Reset() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.closeLocked(); err != nil {
		return err
	}
	a.current = core.RenderedConfig{}
	return nil
}

func (a *Adapter) closeLocked() error {
	if err := a.stopLocked(); err != nil {
		if errors.Is(err, core.ErrCoreStopUnconfirmed) {
			return err
		}
		return errors.Join(err, a.forceStopLocked())
	}
	return nil
}
func (a *Adapter) Rollback(ctx context.Context, revision int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	configuration, known := a.history[revision]
	if !known {
		return errors.New("sing-box successful rollback revision unavailable")
	}
	if err := a.stopLocked(); err != nil {
		return err
	}
	return a.startLocked(ctx, configuration)
}
func (a *Adapter) Health(ctx context.Context) (core.HealthStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.process == nil {
		return a.healthLocked(ctx, nil, 0)
	}
	if a.process.Detached() {
		return core.HealthStatus{}, core.ErrProcessDetached
	}
	exit := a.process.ExitObservation()
	return a.healthLocked(ctx, &exit, a.process.Identity().PID)
}
func (a *Adapter) healthLocked(ctx context.Context, exit *core.ExitObservation, pid int) (core.HealthStatus, error) {
	status := core.HealthStatus{CheckedAt: time.Now().UTC()}
	if err := ctx.Err(); err != nil {
		return status, err
	}
	if exit == nil {
		if err := a.lifecycleReadyLocked(); err != nil {
			return status, err
		}
		return status, errors.New("sing-box core is stopped")
	}
	if exit.Exited {
		return status, errors.Join(errors.New("sing-box core exited"), exit.Err, a.finishExitLocked())
	}
	if exit.Err != nil {
		return status, exit.Err
	}
	if err := a.tailErrorLocked(); err != nil {
		return status, err
	}
	if err := configurationHealth(a.current, pid); err != nil {
		return status, err
	}
	status.Healthy = true
	return status, nil
}
func (a *Adapter) CollectStats(context.Context) (core.StatsBatch, error) {
	return core.StatsBatch{}, ErrTelemetryUnavailable
}

// configurationHealth names the first listener that did not answer, the way the
// Xray adapter does, so a restore log says which one failed. TCP and UDP report
// the same sentinel: the supervisor waits for consecutive listener failures
// before it restarts a core that may still be serving.
func configurationHealth(configuration core.RenderedConfig, pid int) error {
	for _, endpoint := range configuration.HealthEndpoints {
		connection, err := net.DialTimeout("tcp", endpoint, 100*time.Millisecond)
		if err != nil {
			// The sentinel and the dial error both stay in the chain: the
			// restart decision reads one, the log keeps the other.
			return fmt.Errorf("sing-box tcp listener %s unavailable: %w: %w", endpoint, core.ErrListenerUnavailable, err)
		}
		connection.Close()
	}
	for _, endpoint := range configuration.UDPHealthEndpoints {
		if !udpEndpointHealthy(endpoint, pid) {
			return fmt.Errorf("sing-box udp listener %s unavailable: %w", endpoint, core.ErrListenerUnavailable)
		}
	}
	return nil
}
func writeConfiguration(directory, prefix string, data []byte) (string, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(directory, prefix+"*.json")
	if err != nil {
		return "", err
	}
	path := file.Name()
	success := false
	defer func() {
		file.Close()
		if !success {
			os.Remove(path)
		}
	}()
	if err := file.Chmod(0600); err != nil {
		return "", err
	}
	if _, err := file.Write(data); err != nil {
		return "", err
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	success = true
	return path, nil
}

type boundedOutput struct{ bytes.Buffer }

func (w *boundedOutput) Write(data []byte) (int, error) {
	if w.Len()+len(data) > 16384 {
		return 0, io.ErrShortBuffer
	}
	return w.Buffer.Write(data)
}

// versionPattern matches the official `sing-box version` banner. V1 runs official
// upstream cores only (plan D1), so the version is the upstream version. A fork
// binary that still prints a fork version suffix is accepted as its base upstream
// version: the suffix is stripped, because no capability may be derived from it.
var versionPattern = regexp.MustCompile(`(?m)^sing-box version ([0-9]+\.[0-9]+\.[0-9]+)(?:-proxycontrol\.[0-9]+)?\b`)

// Detect reports the capabilities of an official upstream sing-box binary: the
// core name, the upstream version and the protocol matrix.
func Detect(ctx context.Context, path string) (*pb.Capabilities, error) {
	return detect(ctx, path)
}

func detect(ctx context.Context, path string) (*pb.Capabilities, error) {
	executable, err := exec.LookPath(path)
	if err != nil {
		return &pb.Capabilities{}, err
	}
	timeout, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	command := exec.CommandContext(timeout, executable, "version")
	output := &boundedOutput{}
	command.Stdout = output
	command.Stderr = output
	if err := command.Run(); err != nil {
		return &pb.Capabilities{}, err
	}
	match := versionPattern.FindStringSubmatch(output.String())
	if match == nil {
		return &pb.Capabilities{}, errors.New("configured core does not identify as sing-box")
	}
	capabilities := &pb.Capabilities{CoreName: "sing-box", CoreVersion: match[1], ForwardInboundSupported: true}
	// The renderer emits the upstream certificate_path/key_path fields, so this
	// Agent can apply an inbound whose certificate lives on the node. The native
	// check still gates every apply, and the panel only accepts the setting when
	// this bit is reported (v1.4.7 section 3).
	capabilities.TlsCertificateFilesSupported = true
	capabilities.DomainKeywordSupported = true
	capabilities.ExpandedPolicySupported = true
	// The renderer emits local binary rule_set entries the Agent downloaded
	// (v1.5.4 item 5).
	capabilities.NativeRuleSetsSupported = true
	capabilities.InboundEgressSourceSupported = true
	capabilities.OutboundSourceSupported = true
	capabilities.EgressListSupported = true
	capabilities.InboundEgressListSupported = true
	capabilities.DeviceGateSupported = SupportsClashAPI(capabilities)
	if capabilities.DeviceGateSupported {
		capabilities.ObservationContractVersion = 2
	}
	for _, protocol := range []string{"http", "socks5", "shadowsocks", "vless", "trojan"} {
		capabilities.Protocols = append(capabilities.Protocols, &pb.ProtocolCapability{Protocol: protocol, Inbound: true, Outbound: true, Tcp: true, Udp: protocol != "http"})
	}
	tags := buildTags(output.String())
	capabilities.SingboxUserStats = tags["with_v2ray_api"]
	if tags["with_quic"] {
		for _, protocol := range []string{"hysteria2", "tuic"} {
			capabilities.Protocols = append(capabilities.Protocols, &pb.ProtocolCapability{Protocol: protocol, Inbound: true, Outbound: true, Tcp: true, Udp: true})
		}
	}
	if tags["with_wireguard"] && tags["with_gvisor"] {
		// Upstream has no WireGuard inbound that names a user per peer (plan D4),
		// so only the outbound side is reported.
		capabilities.Protocols = append(capabilities.Protocols, &pb.ProtocolCapability{Protocol: "wireguard", Inbound: false, Outbound: true, Tcp: true, Udp: true})
	}
	capabilities.ServerSettingsCombinations = probeRealitySettings(ctx, executable)
	if len(capabilities.ServerSettingsCombinations) > 0 {
		capabilities.ServerSettingsContractVersion = desiredstate.SettingsContractVersion
	}
	return capabilities, nil
}

// buildTags parses the `Tags:` line of the version banner, for example
// `Tags: with_gvisor,with_quic,with_dhcp,with_wireguard,...`.
func buildTags(output string) map[string]bool {
	tags := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		if !strings.HasPrefix(line, "Tags:") {
			continue
		}
		for _, tag := range strings.Split(strings.TrimPrefix(line, "Tags:"), ",") {
			tags[strings.TrimSpace(tag)] = true
		}
	}
	return tags
}

// SupportsClashAPI reports whether the detected core exposes the upstream Clash
// API (`experimental.clash_api`), which is how a sing-box node reports node
// totals and connection counts. Every official upstream release is built with
// the `with_clash_api` tag (verified for 1.14.3).
func SupportsClashAPI(capabilities *pb.Capabilities) bool {
	return capabilities != nil && capabilities.CoreName == "sing-box"
}

// SupportsV2rayAPI requires the detected with_v2ray_api build tag. Versions and
// executable names cannot establish whether this optional API was compiled in.
func SupportsV2rayAPI(capabilities *pb.Capabilities) bool {
	return capabilities != nil && capabilities.CoreName == "sing-box" && capabilities.SingboxUserStats
}
