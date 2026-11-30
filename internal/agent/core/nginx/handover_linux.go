//go:build linux

package nginx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"proxycontrol/internal/agent/core"
	"proxycontrol/internal/platform/id"
)

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	_, readErr := io.Copy(hash, f)
	err = errors.Join(readErr, f.Close())
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// runtimeEnvironment is the part of the environment Nginx itself reads: NGINX
// carries inherited listener sockets.
func runtimeEnvironment(environment []string) map[string]string {
	result := map[string]string{}
	for _, entry := range environment {
		key, value, ok := strings.Cut(entry, "=")
		if ok && key == "NGINX" {
			result[key] = value
		}
	}
	return result
}

func (a *Adapter) claimRuntimeLocked(ctx context.Context, configuration core.RenderedConfig, epoch, executable string, command *exec.Cmd) error {
	config, err := decodeNative(configuration.Data)
	if err != nil {
		return err
	}
	token, err := id.New()
	if err != nil {
		return err
	}
	run := core.CoreRun{Version: core.CoreRunMarkerVersion, Kind: "core-run-marker-v1", NodeID: a.NodeID, Core: a.Name(), Epoch: epoch, Revision: configuration.Revision, Environment: core.ObserveOSEnvironment(), Process: core.ProcessIdentity{Token: token}}
	runHash, err := core.CoreRunSHA256(run)
	if err != nil {
		return err
	}
	executableHash, err := fileDigest(executable)
	if err != nil {
		return err
	}
	capabilities, err := Detect(ctx, executable)
	if err != nil {
		return err
	}
	material := core.RuntimeMaterial{Format: core.CoreRuntimeFormat, State: core.RuntimePrepared, Run: run, RunSHA256: runHash, RenderMetadataVersion: 1, Rendered: configuration, ConfigSHA256: core.HandoverSHA256(configuration.Data), ExecutablePath: executable, ExecutableSHA256: executableHash, ExecutableVersion: capabilities.CoreVersion, Arguments: append([]string(nil), command.Args[1:]...), Environment: runtimeEnvironment(command.Env), DependencySHA256: map[string]string{}}
	// The guard listener is the one private port this core owns; every other
	// reserved port is recorded as a guard-N reservation, as the other cores do.
	for _, port := range configuration.PrivatePorts {
		purpose := "guard-" + strconv.Itoa(port)
		if port == config.Port {
			purpose = core.GuardPortPurpose
		}
		material.PrivatePorts = append(material.PrivatePorts, core.PrivatePort{Port: port, Purpose: purpose})
	}
	if _, err := os.Lstat(core.CoreRuntimePath(a.Directory)); err == nil {
		return core.ErrHandoverConflict
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := core.AccountingKeyForSave(a.Directory); err != nil {
		return err
	}
	a.runtimeMaterial = &material
	if err := core.SaveRuntimeMaterial(a.Directory, material); err != nil {
		return err
	}
	return a.runMarker().ClaimPrepared(run)
}

func (a *Adapter) discardUnstartedRuntimeLocked() error {
	if a.runtimeMaterial == nil {
		return nil
	}
	if err := core.DiscardUnstartedRuntimeMaterial(a.Directory, a.runtimeMaterial.Run); err != nil {
		return err
	}
	a.runtimeMaterial = nil
	return nil
}

func (a *Adapter) activateRuntimeLocked() error {
	m := *a.runtimeMaterial
	m.Run = *a.marker.Run
	executableHash, err := fileDigest(filepath.Join("/proc", strconv.Itoa(m.Run.Process.PID), "exe"))
	if err != nil {
		return err
	}
	if executableHash != m.ExecutableSHA256 {
		return core.ErrHandoverConflict
	}
	digest, err := core.CoreRunSHA256(m.Run)
	if err != nil {
		return err
	}
	// The guard has no traffic sample; its last sample is its start, which is
	// what an adopting Agent needs to see a live, accounted run.
	m.RunSHA256, m.State, m.StartedAt, m.LastSampleAt = digest, core.RuntimeActive, a.startedAt, a.startedAt
	m.GateFree = true // A real new process loaded only the static configuration.
	if err := core.SaveRuntimeMaterial(a.Directory, m); err != nil {
		return err
	}
	a.runtimeMaterial = &m
	return nil
}

func (a *Adapter) recordRuntimeExitLocked() error {
	if a.runtimeMaterial == nil {
		return nil
	}
	m := *a.runtimeMaterial
	if a.marker.Run == nil {
		return core.ErrCoreStopUnconfirmed
	}
	if a.marker.Run.Process.PID == 0 {
		return core.ErrCoreStopUnconfirmed
	}
	m.Run = *a.marker.Run
	var err error
	m.RunSHA256, err = core.CoreRunSHA256(m.Run)
	if err != nil {
		return err
	}
	if m.StartedAt.IsZero() {
		m.StartedAt = a.startedAt
	}
	// The guard carries no traffic, so there is no tail to lose.
	m.State, m.ExitObservedAt, m.TailStatus = core.RuntimeExitObserved, time.Now().UTC(), "unavailable"
	if err := core.SaveRuntimeMaterial(a.Directory, m); err != nil {
		return err
	}
	a.runtimeMaterial = &m
	return nil
}

func (a *Adapter) removeRuntimeLocked(run core.CoreRun) error {
	if a.runtimeMaterial == nil {
		return nil
	}
	if err := core.RemoveRuntimeMaterial(a.Directory, run); err != nil {
		return err
	}
	a.runtimeMaterial = nil
	return nil
}

func (a *Adapter) PrepareHandover(ctx context.Context) (core.HandoverCoreReceipt, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.handoverPrepared = false
	if err := a.handoverAliveLocked(); err != nil {
		return core.HandoverCoreReceipt{}, err
	}
	m := *a.runtimeMaterial
	m.GateFree = true
	m.LastSampleAt = time.Now().UTC()
	if err := core.SaveRuntimeMaterial(a.Directory, m); err != nil {
		return core.HandoverCoreReceipt{}, err
	}
	a.runtimeMaterial = &m
	digest, err := core.RuntimeMaterialSHA256(m)
	if err != nil {
		return core.HandoverCoreReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return core.HandoverCoreReceipt{}, err
	}
	if err := a.handoverAliveLocked(); err != nil {
		return core.HandoverCoreReceipt{}, err
	}
	a.handoverPrepared = true
	return core.HandoverCoreReceipt{Run: m.Run, RuntimeSHA256: digest, LastSampleAt: m.LastSampleAt, Logs: m.Logs}, nil
}

func (a *Adapter) DetachForHandover() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.handoverPrepared {
		return core.ErrHandoverConflict
	}
	if err := a.handoverAliveLocked(); err != nil {
		return err
	}
	a.stopUpstreamLocked()
	if err := a.process.Detach(); err != nil {
		return err
	}
	a.detached = true
	a.handoverPrepared = false
	return nil
}

func (a *Adapter) Adopt(ctx context.Context, material core.RuntimeMaterial, run core.CoreRun) error {
	return a.adopt(ctx, material, run, false)
}

// AdoptForRestart installs the old run before a validated all-core publication.
func (a *Adapter) AdoptForRestart(ctx context.Context, material core.RuntimeMaterial, run core.CoreRun) error {
	return a.adopt(ctx, material, run, true)
}

func (a *Adapter) adopt(ctx context.Context, material core.RuntimeMaterial, run core.CoreRun, forRestart bool) (resultErr error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.adopting = true
	defer func() { a.adopting = false }()
	if a.process != nil || a.detached {
		return core.ErrHandoverConflict
	}
	if err := material.Validate(); err != nil {
		return err
	}
	if material.State != core.RuntimeActive || material.Run != run || run.NodeID != a.NodeID || run.Core != a.Name() || material.LastSampleAt.IsZero() {
		return core.ErrHandoverInvalid
	}
	if !material.GateFree {
		return errors.New(core.CodeGateRecoveryRequired + ": saved gate-free fact unavailable")
	}
	config, err := decodeNative(material.Rendered.Data)
	if err != nil {
		return err
	}
	stored, err := core.LoadRuntimeMaterial(a.Directory)
	if err != nil {
		return err
	}
	expected, err := core.RuntimeMaterialSHA256(material)
	if err != nil {
		return err
	}
	if stored == nil {
		return core.ErrHandoverInvalid
	}
	actual, err := core.RuntimeMaterialSHA256(*stored)
	if err != nil {
		return err
	}
	if actual != expected {
		return core.ErrHandoverConflict
	}
	if !forRestart {
		executable, err := exec.LookPath(a.Path)
		if err != nil {
			return err
		}
		executable, err = filepath.Abs(executable)
		if err != nil {
			return err
		}
		digest, err := fileDigest(executable)
		if err != nil {
			return err
		}
		if executable != material.ExecutablePath || digest != material.ExecutableSHA256 {
			return core.ErrHandoverConflict
		}
		if !reflect.DeepEqual(runtimeEnvironment(core.CoreEnvironment()), material.Environment) {
			return core.ErrHandoverConflict
		}
	}
	handle, err := core.OpenProcessHandle(run)
	if err != nil {
		return err
	}
	// Any failed adoption releases observers only. Never kill or confirm exit.
	defer func() {
		if resultErr != nil {
			a.stopUpstreamLocked()
			resultErr = errors.Join(resultErr, handle.Detach())
			a.process = nil
			a.marker.Clear()
			a.current = core.RenderedConfig{}
			a.runtimeMaterial = nil
		}
	}()
	liveExecutableHash, err := fileDigest(filepath.Join("/proc", strconv.Itoa(run.Process.PID), "exe"))
	if err != nil {
		return err
	}
	if liveExecutableHash != material.ExecutableSHA256 {
		return core.ErrHandoverConflict
	}
	if err := a.runMarker().Adopt(handle, run); err != nil {
		return err
	}
	a.process, a.current, a.marker.Epoch, a.startedAt = handle, material.Rendered, run.Epoch, material.StartedAt
	a.runtimeMaterial = &material
	a.log.path, resultErr = filepath.Abs(filepath.Join(a.Directory, "error.log"))
	if resultErr != nil {
		return resultErr
	}
	if _, err := a.log.tail(); err != nil {
		return err
	}
	a.history = map[int64]core.RenderedConfig{run.Revision: material.Rendered}
	if err := guardHealth(ctx, config.Port); err != nil {
		return err
	}
	if err := a.handoverAliveLocked(); err != nil {
		return err
	}
	if err := core.SaveRuntimeMaterial(a.Directory, *a.runtimeMaterial); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.handoverAliveLocked(); err != nil {
		return err
	}
	a.startUpstreamLocked(config)
	return nil
}

var _ core.HandoverRuntime = (*Adapter)(nil)

// HandoverMatches checks installed inputs before adoption changes any material.
func (a *Adapter) HandoverMatches(material core.RuntimeMaterial, candidate core.RenderedConfig) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	executable, err := exec.LookPath(a.Path)
	if err != nil {
		return false, err
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		return false, err
	}
	hash, err := fileDigest(executable)
	if err != nil {
		return false, err
	}
	return core.HandoverRenderedEqual(material.Rendered, candidate) && executable == material.ExecutablePath && hash == material.ExecutableSHA256 && reflect.DeepEqual(runtimeEnvironment(core.CoreEnvironment()), material.Environment), nil
}

func (a *Adapter) ResumePreparedHandover() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.handoverPrepared = false
}

// ReleaseHandoverOwnership releases observers only, retaining durable evidence.
func (a *Adapter) ReleaseHandoverOwnership() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	var err error
	a.stopUpstreamLocked()
	if a.process != nil {
		err = errors.Join(err, a.process.Detach())
		a.process = nil
	}
	a.marker.Clear()
	a.current = core.RenderedConfig{}
	a.runtimeMaterial = nil
	a.handoverPrepared = false
	return err
}

// RestoreHandoverInputs accepts the saved material of the running guard. The
// guard port itself is adopted by the MultiRuntime from the material's
// core.GuardPortPurpose entry before the candidate render.
func (a *Adapter) RestoreHandoverInputs(material core.RuntimeMaterial) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := material.Validate(); err != nil {
		return err
	}
	if material.Run.NodeID != a.NodeID || material.Run.Core != a.Name() || material.State != core.RuntimeActive {
		return core.ErrHandoverInvalid
	}
	a.handoverDependencies = material.DependencySHA256
	return nil
}

func (a *Adapter) EndHandoverRender() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.handoverDependencies = nil
}

// CheckPreparedHandover is the all-core detach preflight.
func (a *Adapter) CheckPreparedHandover() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.handoverPrepared {
		return core.ErrHandoverConflict
	}
	return a.handoverAliveLocked()
}

// ReclaimDetachedForStop restores stop ownership after a failed detach commit.
func (a *Adapter) ReclaimDetachedForStop(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.detached && (a.process == nil || !a.process.Detached()) {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.runtimeMaterial == nil {
		return core.ErrHandoverInvalid
	}
	handle, err := core.OpenProcessHandle(a.runtimeMaterial.Run)
	if err != nil {
		return err
	}
	a.marker.Clear()
	if err := a.runMarker().Adopt(handle, a.runtimeMaterial.Run); err != nil {
		return errors.Join(err, handle.Detach())
	}
	a.process, a.detached, a.handoverPrepared = handle, false, false
	// DetachForHandover stopped the upstream probe; the guard keeps running here.
	if config, err := decodeNative(a.current.Data); err == nil {
		a.startUpstreamLocked(config)
	}
	return nil
}
