package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"proxycontrol/internal/agent/rulesets"
	"strconv"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
	"proxycontrol/pkg/contracts/scheduler"
)

// MultiRuntime is one revision transaction over independent, fixed adapters.
// Ordering is config ordering; the first user adapter is the compatibility primary.
type MultiRuntime struct {
	hooks            RuntimeHooks
	history          map[int64]RenderedConfig
	mu               sync.Mutex
	primary          string
	names            []string
	runtimes         map[string]Runtime
	current          map[string]RenderedConfig
	expected         map[string]bool
	ports            *PortAllocator
	initialized      bool
	handoverBusy     bool
	handoverErr      error
	handoverPrepared []string
	startupOnly      map[string]bool
	// guardPort is the private listener of the Reality SNI guard. It is allocated
	// once and kept for the Agent's lifetime, or adopted from the running guard's
	// handover material, so user cores and the guard always agree on it.
	guardPort int
}

// ErrSNIGuardCoreMissing refuses a revision with guarded Reality inbounds on an
// Agent without the nginx core. There is no fallback to dialing the handshake
// target directly: that would silently turn the node back into a free relay.
var ErrSNIGuardCoreMissing = errors.New("sni_guard_core_missing")

// GuardPortPurpose marks the guard listener in a core's handover material.
const GuardPortPurpose = "sni-guard"

// GuardRuntime is the Reality SNI guard core. The MultiRuntime injects its
// whitelist and port before Render, because the guard owns no inbound.
type GuardRuntime interface {
	SetGuard(routes []desiredstate.GuardRoute, port int)
}

var ErrNoUserCore = errors.New("no user core is enabled for an inbound without an explicit core")

func NewMultiRuntime(runtimes ...Runtime) (*MultiRuntime, error) {
	m := &MultiRuntime{runtimes: map[string]Runtime{}, current: map[string]RenderedConfig{}, history: map[int64]RenderedConfig{}, expected: map[string]bool{}, ports: &PortAllocator{}}
	for _, r := range runtimes {
		if r == nil || !KnownName(r.Name()) || m.runtimes[r.Name()] != nil {
			return nil, errors.New("invalid multi-core adapter set")
		}
		if m.primary == "" && CarriesUsers(r.Name()) {
			m.primary = r.Name()
		}
		m.names = withCoreName(m.names, r.Name())
		m.runtimes[r.Name()] = r
		if a, ok := r.(interface{ SetPortAllocator(*PortAllocator) }); ok {
			a.SetPortAllocator(m.ports)
		}
	}
	return m, nil
}
func (m *MultiRuntime) Name() string { m.mu.Lock(); defer m.mu.Unlock(); return m.primary }
func (m *MultiRuntime) Component(name string) Runtime {
	m.mu.Lock()
	defer m.mu.Unlock()
	if name == "" {
		name = m.primary
	}
	return m.runtimes[name]
}
func (m *MultiRuntime) ConfigureRuntime(h RuntimeHooks) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hooks = h
	for _, name := range m.names {
		m.runtimes[name].ConfigureRuntime(h)
	}
}
func (m *MultiRuntime) DetectCapabilities(ctx context.Context) (*pb.Capabilities, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := &pb.Capabilities{}
	var cores []*pb.CoreCapability
	for _, name := range m.names {
		c, err := m.runtimes[name].DetectCapabilities(ctx)
		if err != nil || c == nil {
			c = &pb.Capabilities{CoreName: name}
		}
		if name == m.primary {
			result = proto.Clone(c).(*pb.Capabilities)
		}
		cores = append(cores, &pb.CoreCapability{Name: name, Version: c.CoreVersion, Protocols: c.Protocols, SingboxUserStats: c.SingboxUserStats, ForwardInboundSupported: c.ForwardInboundSupported, DeviceGateSupported: c.DeviceGateSupported, ObservationContractVersion: c.ObservationContractVersion, GostContractVersion: gostContract(name), ServerSettingsContractVersion: c.ServerSettingsContractVersion, ServerSettingsCombinations: c.ServerSettingsCombinations, TlsCertificateFilesSupported: c.TlsCertificateFilesSupported, DomainKeywordSupported: c.DomainKeywordSupported, ExpandedPolicySupported: c.ExpandedPolicySupported, NativeRuleSetsSupported: c.NativeRuleSetsSupported, InboundEgressSourceSupported: c.InboundEgressSourceSupported, OutboundSourceSupported: c.OutboundSourceSupported, EgressListSupported: c.EgressListSupported, InboundEgressListSupported: c.InboundEgressListSupported})
	}
	result.Cores, result.MultiCoreSupported = cores, true
	result.CoreOptionalSupported = true
	return result, nil
}

// gostContract is the settings contract the GOST entry carries. Every other core
// keeps the zero value: the field describes GOST settings, not a second
// capability scale for Xray or sing-box.
func gostContract(name string) uint32 {
	if name == desiredstate.CoreGost {
		return desiredstate.GostContractVersion
	}
	return 0
}

// RuleSetPreparer is implemented by cores that read node-native rule set files
// (v1.5.4 item 5). PrepareRuleSets downloads what a revision needs before it is
// rendered; CleanupRuleSets removes files no given state references.
type RuleSetPreparer interface {
	PrepareRuleSets(context.Context, desiredstate.State) (*rulesets.Update, error)
	CleanupRuleSets(...desiredstate.State)
}

// PrepareRuleSets prepares the rule set files of every core that will run part
// of s. Snapshot membership under the lock; downloads do not hold up telemetry
// or membership commands.
func (m *MultiRuntime) PrepareRuleSets(ctx context.Context, s desiredstate.State) (*rulesets.Update, error) {
	update := &rulesets.Update{}
	type preparation struct {
		preparer RuleSetPreparer
		state    desiredstate.State
	}
	var pending []preparation
	m.mu.Lock()
	for _, name := range m.names {
		preparer, ok := m.runtimes[name].(RuleSetPreparer)
		if !ok {
			continue
		}
		part := s.ForCore(name, m.primary)
		active := false
		for _, in := range part.Inbounds {
			active = active || in.Enabled
		}
		if !active {
			continue
		}
		pending = append(pending, preparation{preparer, part})
	}
	m.mu.Unlock()
	for _, item := range pending {
		prepared, err := item.preparer.PrepareRuleSets(ctx, item.state)
		update.Append(prepared)
		if err != nil {
			return update, err
		}
	}
	return update, nil
}

// CleanupRuleSets removes, per core, the rule set files none of states needs.
func (m *MultiRuntime) CleanupRuleSets(states ...desiredstate.State) {
	for _, name := range m.names {
		preparer, ok := m.runtimes[name].(RuleSetPreparer)
		if !ok {
			continue
		}
		parts := make([]desiredstate.State, 0, len(states))
		for _, s := range states {
			parts = append(parts, s.ForCore(name, m.primary))
		}
		preparer.CleanupRuleSets(parts...)
	}
}

func (m *MultiRuntime) Render(ctx context.Context, s desiredstate.State) (RenderedConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.render(ctx, s)
}
func (m *MultiRuntime) render(ctx context.Context, s desiredstate.State) (RenderedConfig, error) {
	if err := s.Validate(); err != nil {
		return RenderedConfig{}, err
	}
	ports := []int{}
	initialize := !m.initialized
	if initialize {
		for _, name := range m.names {
			m.expected[name] = false
		}
		m.initialized = true
	}
	for _, in := range s.Inbounds {
		name := in.Core
		if name == "" {
			name = m.primary
			if name == "" {
				return RenderedConfig{}, ErrNoUserCore
			}
		}
		if m.runtimes[name] == nil || m.startupOnly[name] {
			return RenderedConfig{}, fmt.Errorf("inbound assigns unavailable core %s", name)
		}
		// The GOST-only forward options are checked against the resolved core, so
		// an inbound that follows the primary is judged by the core that runs it.
		if err := desiredstate.ValidateForwardCore(name, in.Settings); err != nil {
			return RenderedConfig{}, fmt.Errorf("inbound %s: %w", in.ID, err)
		}
		if in.Enabled {
			if initialize {
				m.expected[name] = true
			}
			// A forward range reserves every number it listens on, exactly like a
			// single-port inbound reserves its own.
			ports = append(ports, desiredstate.ListenPorts(in.Port, in.Settings)...)
		}
	}
	if err := m.ports.ReserveInbounds(ports); err != nil {
		return RenderedConfig{}, err
	}
	routes := s.GuardRoutes()
	if len(routes) > 0 {
		guarded, err := m.guardStateLocked(s, routes)
		if err != nil {
			return RenderedConfig{}, err
		}
		if initialize {
			m.expected[desiredstate.CoreNginx] = true
		}
		// The user cores render the guarded inbounds with the guard as their
		// handshake target; nothing else in the state changes.
		s = guarded
	}
	r := RenderedConfig{NodeID: s.NodeID, Revision: s.Revision, Cores: map[string]RenderedConfig{}}
	for _, name := range m.names {
		part := s.ForCore(name, m.primary)
		active := name == desiredstate.CoreNginx && len(routes) > 0
		for _, in := range part.Inbounds {
			active = active || in.Enabled
		}

		if !active {
			continue
		}
		c, err := m.runtimes[name].Render(ctx, part)
		if err != nil {
			return r, fmt.Errorf("%s render: %w", name, err)
		}
		for _, in := range part.Inbounds {
			if in.Enabled {
				c.DeviceCredentialIDs = append(c.DeviceCredentialIDs, in.CredentialIDs...)
			}
		}
		r.Cores[name] = c
	}
	// A second render lets every core guard every reserved private listener,
	// including listeners allocated while rendering a later core.
	for _, name := range m.names {
		if previous, ok := r.Cores[name]; ok {
			c, err := m.runtimes[name].Render(ctx, s.ForCore(name, m.primary))
			if err != nil {
				return r, err
			}
			c.DeviceCredentialIDs = previous.DeviceCredentialIDs
			c.PrivatePorts = m.ports.Ports()
			r.Cores[name] = c
		}
	}
	data := map[string]json.RawMessage{}
	for name, c := range r.Cores {
		data[name] = c.Data
	}
	var err error
	r.Data, err = json.Marshal(data)
	return r, err
}

// guardStateLocked prepares the guard for one render and returns the state the
// user cores render: guarded inbounds dial the guard listener instead of their
// handshake target. A missing or startup-only guard is an error, never a reason
// to keep the direct target.
func (m *MultiRuntime) guardStateLocked(s desiredstate.State, routes []desiredstate.GuardRoute) (desiredstate.State, error) {
	guard, ok := m.runtimes[desiredstate.CoreNginx].(GuardRuntime)
	if !ok || m.startupOnly[desiredstate.CoreNginx] {
		return s, ErrSNIGuardCoreMissing
	}
	if m.guardPort == 0 {
		port, err := m.ports.Allocate()
		if err != nil {
			return s, err
		}
		m.guardPort = port
	}
	guard.SetGuard(routes, m.guardPort)
	return s.WithGuardTarget(net.JoinHostPort("127.0.0.1", strconv.Itoa(m.guardPort))), nil
}

func (m *MultiRuntime) Validate(ctx context.Context, c RenderedConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.validate(ctx, c)
}
func (m *MultiRuntime) validate(ctx context.Context, c RenderedConfig) error {
	if c.Cores == nil {
		return errors.New("multi-core rendered metadata missing")
	}
	for name := range c.Cores {
		if m.runtimes[name] == nil {
			return errors.New("unknown rendered core")
		}
	}
	for _, name := range m.names {
		if part, ok := c.Cores[name]; ok {
			if err := m.runtimes[name].Validate(ctx, part); err != nil {
				return fmt.Errorf("%s validation: %w", name, err)
			}
		}
	}
	return nil
}
func (m *MultiRuntime) Apply(ctx context.Context, c RenderedConfig) (ApplyResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handoverBusy || m.handoverErr != nil {
		return ApplyResult{Revision: c.Revision}, errors.Join(ErrHandoverConflict, m.handoverErr)
	}
	r := ApplyResult{Revision: c.Revision}
	if err := m.validate(ctx, c); err != nil {
		r.Code = "validation_failed"
		return r, err
	}
	switched := []string{}
	for _, name := range m.applyOrder(c) {
		next, active := c.Cores[name]
		var err error
		if active {
			var part ApplyResult
			part, err = m.runtimes[name].Apply(ctx, next)
			if err != nil {
				r.FailureStage = part.Code
				r.Message = part.Message
			}
		} else {
			err = m.runtimes[name].Close()
			if err != nil {
				r.FailureStage = "stop_failed"
			}
		}
		// Include the failing adapter: adapters retain their previous config on
		// ordinary failures, but rollback failure must also be repaired here.
		switched = append(switched, name)
		if err != nil {
			r.FailureCore = name
			r.Code = "apply_failed"
			restoreErr := rulesets.RestoreBeforeRestart(ctx)
			undoCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			var undo error
			for i := len(switched) - 1; i >= 0; i-- {
				n := switched[i]
				if previous, ok := m.current[n]; ok {
					_, e := m.runtimes[n].Apply(undoCtx, previous)
					undo = errors.Join(undo, e)
				} else {
					undo = errors.Join(undo, m.runtimes[n].Close())
				}
			}
			r.RolledBack = undo == nil
			if restoreErr != nil || undo != nil {
				r.Code = "rollback_failed"
			}
			return r, errors.Join(err, restoreErr, undo)
		}
	}
	m.initialized = true
	m.current = map[string]RenderedConfig{}
	for _, name := range m.names {
		part, ok := c.Cores[name]
		m.expected[name] = ok
		if ok {
			m.current[name] = part
		}
	}
	m.history[c.Revision] = c
	r.Success, r.Code = true, "success"
	return r, nil
}
func (m *MultiRuntime) Rollback(ctx context.Context, revision int64) error {
	m.mu.Lock()
	c, ok := m.history[revision]
	m.mu.Unlock()
	if !ok {
		return errors.New("core revision not retained")
	}
	_, err := m.Apply(ctx, c)
	return err
}
func (m *MultiRuntime) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var err error
	for _, name := range m.names {
		err = errors.Join(err, m.runtimes[name].Close())
	}
	return err
}

// Reset discards the running baseline while retaining explicit rollback history.
func (m *MultiRuntime) Reset() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var err error
	for _, name := range m.names {
		err = errors.Join(err, ResetAdapter(m.runtimes[name]))
	}
	if err == nil {
		clear(m.current)
		clear(m.expected)
		m.initialized = false
	}
	return err
}

// CoreHealth is one core's reported status together with the adapter error behind
// an unhealthy result. The status carries the stable code the panel receives; the
// error is the reason the Agent logs when it restores that core.
type CoreHealth struct {
	Status *pb.CoreStatus
	Err    error
}

func (m *MultiRuntime) CoreHealths(ctx context.Context) []CoreHealth {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.coreHealthsLocked(ctx)
}
func (m *MultiRuntime) coreHealthsLocked(ctx context.Context) []CoreHealth {
	items := []CoreHealth{}
	for _, name := range m.names {
		r := m.runtimes[name]
		status := &pb.CoreStatus{Name: name, Healthy: true}
		var reason error
		if m.handoverErr != nil {
			status.Healthy, status.Error = false, HandoverFailureCode(m.handoverErr)
			reason = m.handoverErr
		}
		if m.expected[name] && m.handoverErr == nil {
			h, err := r.Health(ctx)
			status.Healthy = err == nil && h.Healthy
			if !status.Healthy {
				status.Error = "core_unhealthy"
				if errors.Is(err, ErrCoreStopUnconfirmed) {
					status.Error = "core_lifecycle_unconfirmed"
				}
				reason = err
				// The panel receives the code above, never this text.
				if reason == nil {
					reason = errors.New("unhealthy")
				}
			}
		}
		if source, ok := r.(interface{ CoreStartedAt() time.Time }); ok {
			if at := source.CoreStartedAt(); !at.IsZero() {
				status.StartedAt = timestamppb.New(at)
			}
		}
		if source, ok := r.(interface {
			TrafficSourceStatus() *pb.TrafficSourceStatus
		}); ok {
			status.TrafficSourceStatus = source.TrafficSourceStatus()
		}
		// The guard's upstream probes are reported, never folded into its health.
		if source, ok := r.(interface {
			GuardTargets() []*pb.GuardTargetStatus
		}); ok && m.expected[name] {
			status.GuardTargets = source.GuardTargets()
		}
		items = append(items, CoreHealth{Status: status, Err: reason})
	}
	return items
}
func (m *MultiRuntime) CoreStatuses(ctx context.Context) []*pb.CoreStatus {
	statuses := []*pb.CoreStatus{}
	for _, item := range m.CoreHealths(ctx) {
		statuses = append(statuses, item.Status)
	}
	return statuses
}
func (m *MultiRuntime) Health(ctx context.Context) (HealthStatus, error) {
	m.mu.Lock()
	blocked := m.handoverErr
	m.mu.Unlock()
	if blocked != nil {
		return HealthStatus{CheckedAt: time.Now()}, blocked
	}
	h := HealthStatus{Healthy: true, CheckedAt: time.Now()}
	var err error
	for _, item := range m.CoreHealths(ctx) {
		h.Healthy = h.Healthy && item.Status.Healthy
		if item.Err != nil {
			err = errors.Join(err, fmt.Errorf("%s: %w", item.Status.Name, item.Err))
		}
	}
	return h, err
}
func (m *MultiRuntime) RestoreCore(ctx context.Context, name string, state desiredstate.State) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handoverBusy || m.handoverErr != nil {
		return errors.Join(ErrHandoverConflict, m.handoverErr)
	}
	if m.runtimes[name] == nil {
		return errors.New("unknown core")
	}
	// Reserve node-wide listeners, then render and switch only the selected core.
	ports := []int{}
	for _, in := range state.Inbounds {
		if in.Enabled {
			ports = append(ports, desiredstate.ListenPorts(in.Port, in.Settings)...)
		}
	}
	if err := m.ports.ReserveInbounds(ports); err != nil {
		return err
	}
	// The guard derives its configuration from the guarded inbounds and the
	// user cores dial it, exactly as in a full render: a restore must neither
	// stop the guard nor send a guarded inbound back to its direct target.
	routes := state.GuardRoutes()
	if len(routes) > 0 {
		guarded, err := m.guardStateLocked(state, routes)
		if err != nil {
			return err
		}
		state = guarded
	}
	subset := state.ForCore(name, m.primary)
	active := name == desiredstate.CoreNginx && len(routes) > 0
	for _, in := range subset.Inbounds {
		active = active || in.Enabled
	}
	var part RenderedConfig
	var err error
	if active {
		part, err = m.runtimes[name].Render(ctx, subset)
		if err != nil {
			return err
		}
		part.PrivatePorts = m.ports.Ports()
		// A targeted binary update can discover a new API/probe listener. Do
		// not open it while a healthy peer still has the old guard set. An
		// ordinary all-core publication can install the expanded guards first.
		for peer, previous := range m.current {
			if peer == name {
				continue
			}
			guarded := map[int]bool{}
			for _, port := range previous.PrivatePorts {
				guarded[port] = true
			}
			for _, port := range part.PrivatePorts {
				if !guarded[port] {
					return errors.New("new private listener requires an all-core revision before targeted activation")
				}
			}
		}
	}
	if !active {
		if err := m.runtimes[name].Close(); err != nil {
			return err
		}
		delete(m.current, name)
		m.expected[name] = false
		return nil
	}
	if err := m.runtimes[name].Validate(ctx, part); err != nil {
		return err
	}
	if _, err := m.runtimes[name].Apply(ctx, part); err != nil {
		return err
	}
	for _, in := range subset.Inbounds {
		if in.Enabled {
			part.DeviceCredentialIDs = append(part.DeviceCredentialIDs, in.CredentialIDs...)
		}
	}
	m.current[name], m.expected[name] = part, true
	return nil
}
func (m *MultiRuntime) SupportsAccountTelemetry() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, name := range m.names {
		if m.expected[name] {
			return true
		}
	}
	return false
}
func (m *MultiRuntime) SampleTraffic(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var err error
	for _, name := range m.names {
		if m.expected[name] {
			err = errors.Join(err, m.runtimes[name].SampleTraffic(ctx))
		}
	}
	return err
}
func (m *MultiRuntime) CollectStats(ctx context.Context) (StatsBatch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var total StatsBatch
	var err error
	for _, name := range m.names {
		if !m.expected[name] {
			continue
		}
		s, e := m.runtimes[name].CollectStats(ctx)
		err = errors.Join(err, e)
		total.Upload += s.Upload
		total.Download += s.Download
		total.Connections += s.Connections
	}
	return total, err
}
func (m *MultiRuntime) OutboundHealth() map[string]scheduler.Health {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := map[string]scheduler.Health{}
	for _, name := range m.names {
		for id, h := range m.runtimes[name].OutboundHealth() {
			if old, ok := result[id]; ok {
				h.Healthy = h.Healthy && old.Healthy
			}
			result[id] = h
		}
	}
	return result
}

var _ Runtime = (*MultiRuntime)(nil)

func (m *MultiRuntime) CoreActive(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.expected[name]
}

// withCoreName appends a core to the switch order. The Nginx guard always goes
// first, whatever the configured or installation order: it must be listening
// before the user cores that point at it switch, and it rolls back after them.
func withCoreName(names []string, name string) []string {
	if name == desiredstate.CoreNginx {
		return append([]string{name}, names...)
	}
	return append(names, name)
}

// applyOrder is the switch order of one revision: the configured order, except
// that a guard this revision no longer runs stops last, after the user cores
// have left it. Other inactive cores keep their place, so a port moving between
// two user cores is released before it is bound again.
func (m *MultiRuntime) applyOrder(c RenderedConfig) []string {
	order := make([]string, 0, len(m.names))
	guardStops := false
	for _, name := range m.names {
		if _, active := c.Cores[name]; name == desiredstate.CoreNginx && !active {
			guardStops = true
			continue
		}
		order = append(order, name)
	}
	if guardStops {
		order = append(order, desiredstate.CoreNginx)
	}
	return order
}
