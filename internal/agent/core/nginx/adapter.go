package nginx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"proxycontrol/internal/agent/core"
	"proxycontrol/internal/platform/id"
	"proxycontrol/internal/platform/vault"
	"proxycontrol/pkg/contracts/desiredstate"
	"proxycontrol/pkg/contracts/scheduler"
)

// Adapter runs the qui-built Nginx as the Reality SNI guard. Like GOST it is a
// restart-on-apply core: a revision stops the exact child, installs the new file
// and starts again. Established Reality tunnels do not depend on the guard (the
// REALITY server closes its target connection after the handshake), so a restart
// only affects handshakes in flight at that moment.
type Adapter struct {
	Path      string
	Directory string
	NodeID    string

	mu                   sync.Mutex
	hooks                core.RuntimeHooks
	process              core.ProcessHandle
	runtimeMaterial      *core.RuntimeMaterial
	handoverPrepared     bool
	detached             bool
	adopting             bool
	handoverDependencies map[string]string
	stopPending          bool
	startedAt            time.Time
	log                  childLog
	marker               core.RunMarker
	current              core.RenderedConfig
	history              map[int64]core.RenderedConfig

	// routes and port are injected by the MultiRuntime before Render; the guard
	// has no inbound of its own to derive them from.
	routes []desiredstate.GuardRoute
	port   int

	// probeInterval is the upstream probe period; zero means upstreamInterval.
	probeInterval time.Duration
	upstream      upstreamProber
}

// nativeConfig is the revision's native configuration. It keeps the routes and
// the port next to the rendered text, so health, probing and adoption read the
// same values the running child was started with.
type nativeConfig struct {
	Port   int                       `json:"port"`
	Routes []desiredstate.GuardRoute `json:"routes"`
	Config string                    `json:"config"`
}

func decodeNative(data []byte) (nativeConfig, error) {
	var config nativeConfig
	if err := json.Unmarshal(data, &config); err != nil || config.Port < 1 || config.Port > 65535 || len(config.Routes) == 0 || config.Config == "" {
		return nativeConfig{}, errors.New("invalid nginx native configuration")
	}
	return config, nil
}

func (a *Adapter) Name() string { return CoreName }

func (a *Adapter) ConfigureRuntime(hooks core.RuntimeHooks) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.hooks = hooks
}

func (a *Adapter) ExecutablePath() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Path
}

// SetGuard injects the whitelist and the private listener port of the next
// Render. The MultiRuntime calls it under its own lock, before rendering.
func (a *Adapter) SetGuard(routes []desiredstate.GuardRoute, port int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.routes = append([]desiredstate.GuardRoute(nil), routes...)
	a.port = port
}

// GuardPort is the port of the last injected guard, 0 when none was injected.
func (a *Adapter) GuardPort() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.port
}

// SupportsAccountTelemetry is false: the guard carries handshakes, not user
// traffic, and has no account counter.
func (a *Adapter) SupportsAccountTelemetry() bool { return false }

// OutboundHealth is empty: the guard has no outbound.
func (a *Adapter) OutboundHealth() map[string]scheduler.Health {
	return map[string]scheduler.Health{}
}

// SampleTraffic reports nothing: handshake bytes are not user traffic.
func (a *Adapter) SampleTraffic(context.Context) error { return nil }

// CollectStats contributes nothing to the node total for the same reason.
func (a *Adapter) CollectStats(context.Context) (core.StatsBatch, error) {
	return core.StatsBatch{}, nil
}

// SelectExecutable switches to a downloaded binary after its process stopped.
func (a *Adapter) SelectExecutable(ctx context.Context, path string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.process != nil {
		return errors.New("nginx executable cannot change while running")
	}
	if err := a.lifecycleReadyLocked(); err != nil {
		return err
	}
	if _, err := Detect(ctx, path); err != nil {
		return err
	}
	a.Path = path
	a.current = core.RenderedConfig{}
	a.history = nil
	return nil
}

// ValidateExecutable is the preflight of a downloaded core: it identifies the
// binary and checks the configuration with it before the image is switched in.
func (a *Adapter) ValidateExecutable(ctx context.Context, path string, configuration core.RenderedConfig) (string, error) {
	version, err := a.DetectVersion(ctx, path)
	if err != nil {
		return "", err
	}
	validator := &Adapter{Path: path, Directory: a.Directory}
	if err := validator.Validate(ctx, configuration); err != nil {
		return "", err
	}
	return version, nil
}

// childLog keeps the tail of the child's stderr. On Linux the child writes to
// error.log in the runtime directory and the tail is read from there.
type childLog struct {
	mu   sync.Mutex
	data []byte
	path string
}

const childLogLimit = 4096

func (l *childLog) Write(data []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.data = append(l.data, data...)
	if len(l.data) > childLogLimit {
		l.data = append([]byte(nil), l.data[len(l.data)-childLogLimit:]...)
	}
	return len(data), nil
}

func (l *childLog) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.data = nil
	l.path = ""
}

func (l *childLog) tail() (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.path != "" {
		return readErrorLogTail(l.path)
	}
	return strings.TrimSpace(string(l.data)), nil
}

var _ io.Writer = (*childLog)(nil)

// Apply validates the revision, stops the exact child and starts the new one. A
// candidate that does not settle restores the previous revision.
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
		result.Message = err.Error()
		return result, err
	}
	if err := a.stopLocked(); err != nil {
		result.Code = "stop_failed"
		result.Message = "could not stop previous core"
		return result, err
	}
	if err := a.startLocked(ctx, configuration); err != nil {
		result.Code = "start_failed"
		result.Message = fmt.Sprintf("nginx startup or settle check failed: %v", err)
		if a.current.Revision > 0 {
			rollbackCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			rollbackErr := a.startLocked(rollbackCtx, a.current)
			cancel()
			if rollbackErr != nil {
				result.Code = "rollback_failed"
				result.Message = fmt.Sprintf("nginx failed and the previous revision could not restart: %v", rollbackErr)
				return result, errors.Join(err, rollbackErr)
			}
			result.RolledBack = true
		}
		return result, errors.New(result.Message)
	}
	if a.history == nil {
		a.history = map[int64]core.RenderedConfig{}
	}
	a.history[configuration.Revision] = configuration
	result.Success = true
	result.Code = "success"
	result.Message = "configuration applied and healthy"
	return result, nil
}

// Rollback starts a retained revision again.
func (a *Adapter) Rollback(ctx context.Context, revision int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	target, exists := a.history[revision]
	if !exists {
		return errors.New("rollback revision is not loaded; use Reconciler to restore its encrypted snapshot")
	}
	if err := a.stopLocked(); err != nil {
		return err
	}
	return a.startLocked(ctx, target)
}

func (a *Adapter) startLocked(ctx context.Context, configuration core.RenderedConfig) (resultErr error) {
	if a.stopPending {
		return core.ErrCoreStopUnconfirmed
	}
	if err := a.lifecycleReadyLocked(); err != nil {
		return err
	}
	config, err := decodeNative(configuration.Data)
	if err != nil {
		return err
	}
	directory, err := filepath.Abs(a.Directory)
	if err != nil {
		return err
	}
	executable, err := exec.LookPath(a.Path)
	if err != nil {
		return err
	}
	absolute, err := filepath.Abs(executable)
	if err != nil {
		return err
	}
	epoch, err := id.New()
	if err != nil {
		return err
	}
	command := exec.Command(absolute, commandArguments(directory, filepath.Join(directory, ConfigFile))...)
	command.Env = core.CoreEnvironment()
	command.SysProcAttr = core.CoreProcessAttributes()
	if err := a.claimRuntimeLocked(ctx, configuration, epoch, absolute, command); err != nil {
		return errors.Join(err, a.discardUnstartedRuntimeLocked())
	}
	if err := writeConfig(directory, []byte(config.Config)); err != nil {
		return errors.Join(err, a.runMarker().Abandon(), a.discardUnstartedRuntimeLocked())
	}
	// A killed guard leaves its reject socket behind, and Nginx cannot bind a
	// unix listener over an existing file.
	if err := os.Remove(filepath.Join(directory, RejectSocket)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.Join(err, a.runMarker().Abandon(), a.discardUnstartedRuntimeLocked())
	}
	a.log.reset()
	command.Stdout = io.Discard
	if err := a.openErrorLogLocked(command); err != nil {
		return errors.Join(err, a.runMarker().Abandon(), a.discardUnstartedRuntimeLocked())
	}
	outputOpen := true
	defer func() {
		if outputOpen {
			resultErr = errors.Join(resultErr, closeCommandErrorLog(command))
		}
	}()
	if err := command.Start(); err != nil {
		return errors.Join(err, a.runMarker().Abandon(), a.discardUnstartedRuntimeLocked())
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
	if err := closeCommandErrorLog(command); err != nil {
		return err
	}
	if err := settle(ctx, handle, config.Port, a.log.tail); err != nil {
		return err
	}
	if err := a.activateRuntimeLocked(); err != nil {
		return err
	}
	if err := a.handoverAliveLocked(); err != nil {
		return err
	}
	a.current = configuration
	a.startUpstreamLocked(config)
	accepted = true
	return nil
}

// commandArguments starts Nginx with its prefix, configuration and early error
// log all inside the runtime directory, whatever paths the binary was built with.
func commandArguments(directory, config string) []string {
	return []string{"-e", "stderr", "-p", directory + string(filepath.Separator), "-c", config}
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
	return a.forceStopLocked()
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
	err := a.stopLocked()
	if err == nil || errors.Is(err, core.ErrCoreStopUnconfirmed) {
		return err
	}
	return errors.Join(err, a.forceStopLocked())
}

// UnconfirmedStop reports that the last forced stop could not confirm the exact
// child's exit, or that a durable marker still names an unproven child.
func (a *Adapter) UnconfirmedStop() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopPending {
		return true
	}
	observation, err := a.runMarker().Observe(a.runningChildLocked())
	return err != nil || observation == core.CoreRunBlocked
}

// CoreStartedAt is the start time of the running child; the zero value means
// nothing was measured.
func (a *Adapter) CoreStartedAt() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.runningChildLocked() {
		return time.Time{}
	}
	return a.startedAt
}

// writePrivate creates a 0600 file through a random name, syncs it and returns the
// path. A caller that keeps the file renames it; everything else removes it.
func writePrivate(directory, pattern string, data []byte) (string, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(directory, pattern)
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

// writeConfig installs the live configuration under its fixed name in one rename.
func writeConfig(directory string, data []byte) error {
	path, err := writePrivate(directory, "."+ConfigFile+"-*", data)
	if err != nil {
		return err
	}
	if err := os.Rename(path, filepath.Join(directory, ConfigFile)); err != nil {
		os.Remove(path)
		return err
	}
	return vault.SyncDir(directory)
}

var (
	_ core.Runtime       = (*Adapter)(nil)
	_ core.BinaryRuntime = (*Adapter)(nil)
)

// runMarker binds the shared core-run marker to this adapter's runtime
// directory, node and core name.
func (a *Adapter) runMarker() *core.RunMarker {
	a.marker.Directory, a.marker.NodeID, a.marker.Core = a.Directory, a.NodeID, CoreName
	return &a.marker
}
