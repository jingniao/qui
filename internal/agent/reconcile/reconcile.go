package reconcile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"proxycontrol/internal/agent/configuration"
	"proxycontrol/internal/agent/core"
	"proxycontrol/internal/agent/hostlist"
	"proxycontrol/internal/agent/hostnet"
	"proxycontrol/internal/agent/rulesets"
	"proxycontrol/internal/platform/vault"
	"proxycontrol/pkg/contracts/desiredstate"
	"sort"
	"strconv"
	"sync"
	"time"
)

// ErrRuntimeRestore reports a retained revision that decodes and verifies but
// cannot be started with the installed core, for example a sing-box revision
// with Hysteria2 inbounds after the node switched to Xray. The revision is
// intact, so the caller keeps the Agent alive with the core stopped and waits
// for a revision the installed core can run instead of crash-looping.
var ErrRuntimeRestore = errors.New("retained revision could not be started with the installed core")

type Manifest struct {
	Revision        int64   `json:"revision"`
	Digest          string  `json:"digest"`
	Successful      []int64 `json:"successful"`
	SuccessReceipts []int64 `json:"success_receipts,omitempty"`
}
type Receipt struct {
	Digest string           `json:"digest"`
	Result core.ApplyResult `json:"result"`
}
type Reconciler struct {
	Directory, NodeID string
	Adapter           core.Adapter
	PrepareStorage    func(context.Context, desiredstate.State) error
	NetworkAvailable  networkAvailable
	// HostNetworkDirectory is the helper spool directory of the server-wide
	// enforced source. An empty value, or a directory that does not exist, means
	// the helper is not installed, which is the normal state of an install that
	// predates the feature.
	HostNetworkDirectory string
	// HostList caches resolved IP addresses for server destination list domains.
	HostList *hostlist.Resolver
	// OnHostListCommit, when set, is called after committing a revision whose
	// server destination list contains domains so the caller can trigger an
	// asynchronous refresh without blocking Apply.
	OnHostListCommit func()
	// ControlAddress is the panel control address the enforced-source proof dials.
	ControlAddress string
	// HostNetworkSync replaces the whole helper interaction. It is a test seam;
	// nil selects syncHostNetwork.
	HostNetworkSync func(ctx context.Context, network desiredstate.Network) error
	// HostNetworkPortHops are the enabled Hysteria2 hop ranges of the revision
	// being applied, collected before the helper is driven.
	HostNetworkPortHops    []hostnet.PortHop
	RequireSuccessReceipts bool
	mu                     sync.Mutex
	// hostNetworkMu serializes writes to the host-network helper between publish
	// and periodic domain refreshes. Lock order is always mu -> hostNetworkMu.
	hostNetworkMu         sync.Mutex
	hostNetworkGen        uint64
	lastHostListApplied   appliedHostList
	manifest              Manifest
	vault                 *vault.Vault
	renderedDigest        string
	coreUpdateHold        bool
	coreUpdateHoldInvalid bool
	componentHolds        map[string]bool
	componentHoldsInvalid map[string]bool
	controlOnly           bool
	startupErr            error
	restoreErr            error
	// sourceDigest and sourceTargets cache the source bindings MissingSources
	// checks, keyed by the digest of the running revision they were read from.
	sourceDigest  string
	sourceTargets []sourceTarget
	// hostListDigest, hostListActive and hostListDomains cache the server
	// destination list metadata HostListStatus reports, keyed by the running
	// revision digest.
	hostListDigest  string
	hostListActive  bool
	hostListDomains []string
}

func New(directory, nodeID string, adapter core.Adapter) (*Reconciler, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	manifest, err := readCurrentManifest(directory)
	if err != nil {
		return nil, err
	}
	var configurationVault *vault.Vault
	if manifest == nil {
		configurationVault, err = vault.Open(filepath.Join(directory, "configuration.key"))
	} else {
		key, keyErr := readInspectionFile(filepath.Join(directory, "configuration.key"), 32)
		if keyErr != nil {
			return nil, keyErr
		}
		configurationVault, err = vault.FromKey(key)
		clear(key)
	}
	if err != nil {
		return nil, err
	}
	result := &Reconciler{Directory: directory, NodeID: nodeID, Adapter: adapter, vault: configurationVault}
	if manifest != nil {
		result.manifest = *manifest
	}
	result.loadReleaseHold()
	result.loadComponentHolds()
	return result, nil
}

// NewControlOnly is for a worker whose supervisor has retained an unresolved
// Agent recovery. This instance cannot activate the proxy core; resuming data
// service requires a newly authenticated worker, not a remote unhold command.
func NewControlOnly(directory, nodeID string, adapter core.Adapter) (*Reconciler, error) {
	r, err := New(directory, nodeID, adapter)
	if err != nil {
		return nil, err
	}
	r.controlOnly = true
	return r, nil
}
func digest(data []byte) string      { hash := sha256.Sum256(data); return hex.EncodeToString(hash[:]) }
func (r *Reconciler) Current() int64 { r.mu.Lock(); defer r.mu.Unlock(); return r.manifest.Revision }
func (r *Reconciler) Apply(ctx context.Context, state desiredstate.State) (core.ApplyResult, error) {
	return r.apply(ctx, state, nil, false)
}

// PrepareRuleSets downloads candidates without changing live files or holding
// the reconciler lock. The caller owns the returned update even on failure.
func (r *Reconciler) PrepareRuleSets(ctx context.Context, state desiredstate.State) (*rulesets.Update, error) {
	if state.NodeID != r.NodeID {
		return nil, errors.New("DesiredState belongs to another node")
	}
	if err := state.Validate(); err != nil {
		return nil, err
	}
	if preparer, ok := r.Adapter.(core.RuleSetPreparer); ok {
		return preparer.PrepareRuleSets(ctx, state)
	}
	return nil, nil
}

// ApplyPrepared consumes candidates downloaded outside the control loop.
func (r *Reconciler) ApplyPrepared(ctx context.Context, state desiredstate.State, update *rulesets.Update) (core.ApplyResult, error) {
	return r.apply(ctx, state, update, true)
}

func (r *Reconciler) apply(ctx context.Context, state desiredstate.State, update *rulesets.Update, prepared bool) (result core.ApplyResult, resultErr error) {
	triggerHostList := false
	defer func() {
		if triggerHostList && r.OnHostListCommit != nil {
			r.OnHostListCommit()
		}
	}()
	r.mu.Lock()
	defer r.mu.Unlock()
	committed := false
	defer func() {
		if !committed {
			if err := update.Rollback(); err != nil {
				result.Success, result.Code = false, "rollback_failed"
				resultErr = errors.Join(resultErr, err)
			}
		}
	}()
	result = core.ApplyResult{Revision: state.Revision}
	if r.anyCoreHold() || r.controlOnly {
		return result, core.ErrReleaseRecovery
	}
	if state.NodeID != r.NodeID {
		return result, errors.New("DesiredState belongs to another node")
	}
	if err := state.Validate(); err != nil {
		return result, err
	}
	if multi, ok := r.Adapter.(*core.MultiRuntime); ok && multi.Name() == "" {
		for _, inbound := range state.Inbounds {
			if inbound.Core == "" {
				result.Code, result.Message = "no_user_core", core.ErrNoUserCore.Error()
				return result, core.ErrNoUserCore
			}
		}
	}
	if err := r.verifyRequiredSuccessReceipt(r.manifest); err != nil {
		return result, err
	}
	desired, err := json.Marshal(state)
	if err != nil {
		return result, err
	}
	hash := digest(desired)
	revisionDir := filepath.Join(r.Directory, "revisions", strconv.FormatInt(state.Revision, 10))
	if data, err := os.ReadFile(filepath.Join(revisionDir, "result.json")); err == nil {
		var receipt Receipt
		if err := json.Unmarshal(data, &receipt); err != nil {
			return result, err
		}
		if receipt.Digest != hash {
			return result, errors.New("immutable revision changed")
		}
		if !receipt.Result.Success {
			return receipt.Result, errors.New(receipt.Result.Code)
		}
	}
	if state.Revision == r.manifest.Revision {
		if hash != r.manifest.Digest {
			return result, errors.New("immutable revision changed")
		}
		original, err := r.readSuccessReceipt(state.Revision, hash)
		if err != nil {
			return result, err
		}
		if original == nil && r.manifest.requiresSuccessReceipt(state.Revision) {
			return result, errors.New("required original successful apply receipt is missing")
		}
		if health, err := r.healthLocked(ctx); err == nil && health.Healthy {
			if original != nil {
				return *original, nil
			}
			return core.ApplyResult{Revision: state.Revision, Success: true, Code: "success", Message: "revision already applied"}, nil
		}
	}
	if state.Revision < r.manifest.Revision {
		return result, errors.New("older revision requires explicit rollback")
	}
	if state.Revision != r.manifest.Revision {
		if _, err := os.Lstat(r.successReceiptPath(state.Revision)); err == nil {
			return result, errors.New("retained success without matching committed manifest requires recovery")
		} else if !errors.Is(err, os.ErrNotExist) {
			return result, err
		}
	}
	// A fresh installation has no current.json, and startup refuses retained
	// revisions without one. Commit the empty manifest before the first
	// revision directory can appear, so a failed first apply stays restartable.
	if err := r.ensureCurrentManifest(); err != nil {
		return result, err
	}
	// The outbound source address and interface are node-local facts, not
	// syntax: they are checked before rendering, and a missing address or
	// interface is a temporary failure that the next attempt retries.
	if err := r.verifyOutboundNetworks(state); err != nil {
		result.Code = networkUnavailableCode
		result.Message = err.Error()
		return result, err
	}
	// Re-applying the retained revision is the one case where a render or
	// validation failure must not be cached: the revision directory is the only
	// copy of the configuration that can still be restored, and the installed
	// core may simply be unable to render it (for example sing-box to Xray). It
	// is reported without touching disk so the next revision still applies.
	retainedRevision := state.Revision == r.manifest.Revision
	// Native rule set files are fetched here, before rendering, so the cores
	// never reach the network and a revision that depends on a file that was
	// never downloaded fails through the ordinary failure path. The failure
	// is temporary (the next attempt downloads again), so it is not cached.
	if !prepared {
		update, err = r.PrepareRuleSets(ctx, state)
		if err != nil {
			result.Code = "apply_failed"
			if errors.Is(err, rulesets.ErrUnavailable) {
				result.Code = rulesets.Code
			}
			result.Message = err.Error()
			return result, err
		}
	}
	if err := update.Activate(); err != nil {
		result.Code = "rule_set_activate_failed"
		return result, err
	}
	ctx = update.Context(ctx)
	rendered, err := r.Adapter.Render(ctx, state)
	if err != nil {
		result.Code = "render_failed"
		result.Message = err.Error()
		if !retainedRevision && !update.Changed() {
			if saveErr := recordPermanentFailure(revisionDir, hash, result); saveErr != nil {
				return result, saveErr
			}
		}
		return result, err
	}
	if err := r.Adapter.Validate(ctx, rendered); err != nil {
		result.Code = "validation_failed"
		result.Message = err.Error()
		if !retainedRevision && !update.Changed() && permanentFailure(result.Code, err) {
			if saveErr := recordPermanentFailure(revisionDir, hash, result); saveErr != nil {
				return result, errors.Join(err, saveErr)
			}
		}
		return result, err
	}
	// Failures before the core is touched carry a fixed code and the error text,
	// so the Agent log can say why the apply was refused.
	early := func(code string, err error) (core.ApplyResult, error) {
		result.Code, result.Message = code, err.Error()
		return result, err
	}
	if r.PrepareStorage != nil {
		if err := r.PrepareStorage(ctx, state); err != nil {
			return early(storagePreflightFailedCode, err)
		}
	}
	if err := os.MkdirAll(revisionDir, 0700); err != nil {
		return early(revisionStoreFailedCode, err)
	}
	if existing, err := r.readRevision(state.Revision); err == nil && digest(existing) != hash {
		return early(revisionStoreFailedCode, errors.New("saved revision is immutable"))
	}
	sealedDesired, err := r.vault.Seal(desired)
	if err != nil {
		return early(revisionStoreFailedCode, err)
	}
	if err := writeFile(filepath.Join(revisionDir, "desired.json.enc"), sealedDesired); err != nil {
		return early(revisionStoreFailedCode, err)
	}
	sealedCore, err := r.vault.Seal(rendered.Data)
	if err != nil {
		return early(revisionStoreFailedCode, err)
	}
	if err := writeFile(filepath.Join(revisionDir, "core.json.enc"), sealedCore); err != nil {
		return early(revisionStoreFailedCode, err)
	}
	// Marked sockets depend on the nft rule to override source exemptions.
	// Install and confirm it before any such core can accept traffic.
	hostNetworkApplied := state.NeedsForcedEgress()
	if hostNetworkApplied {
		if err := r.applyHostNetwork(ctx, state); err != nil {
			code := hostNetworkFailedCode
			if restoreErr := r.restoreCurrentHostNetwork(ctx); restoreErr != nil {
				code, err = "rollback_failed", errors.Join(err, restoreErr)
			}
			if !retainedRevision {
				err = errors.Join(err, os.RemoveAll(revisionDir))
			}
			return early(code, err)
		}
	}
	result, err = r.Adapter.Apply(ctx, rendered)
	if err != nil {
		if hostNetworkApplied {
			if restoreErr := r.restoreCurrentHostNetwork(ctx); restoreErr != nil {
				result.Code = "rollback_failed"
				result.RolledBack = false
				err = errors.Join(err, restoreErr)
			}
		}
		// The retained revision is the only copy a later startup can restore,
		// so re-applying it reports the failure without touching its directory:
		// a removed directory, or one holding only a failure receipt, would turn
		// the next Restore into a fatal read error and bring the crash loop back.
		if retainedRevision {
			return result, err
		}
		if permanentFailure(result.Code, err) && !update.Changed() {
			if saveErr := recordPermanentFailure(revisionDir, hash, result); saveErr != nil {
				return result, errors.Join(err, saveErr)
			}
			return result, err
		}
		// A stop, start, health or rollback failure may succeed on retry, so it
		// is not cached. Remove the whole revision directory: its sealed desired
		// and core snapshots must not linger after a failed apply.
		if removeErr := os.RemoveAll(revisionDir); removeErr != nil {
			return result, errors.Join(err, removeErr)
		}
		return result, err
	}
	// The server-wide enforced source must mirror the revision that is about to
	// be committed, so the helper is driven before the manifest: a failure
	// restores the previous runtime and the previous rules on the host and is
	// retried like any other temporary failure.
	var hostNetworkErr error
	if !hostNetworkApplied {
		hostNetworkErr = r.applyHostNetwork(ctx, state)
	}
	if err := hostNetworkErr; err != nil {
		result.Success = false
		result.Code = hostNetworkFailedCode
		result.Message = err.Error()
		if r.manifest.Revision == 0 {
			return r.compensateFirstApply(ctx, update, revisionDir, result, err)
		}
		if restoreErr := update.Rollback(); restoreErr != nil {
			result.Code = "rollback_failed"
			return result, errors.Join(err, restoreErr)
		}
		if rollbackErr := r.restoreRuntimeLocked(ctx, r.manifest.Revision); rollbackErr != nil {
			result.Code = "rollback_failed"
			return result, errors.Join(err, rollbackErr)
		}
		result.RolledBack = true
		// The retained revision keeps its directory here too, for the same
		// reason as a failed apply above.
		if !retainedRevision {
			if removeErr := os.RemoveAll(revisionDir); removeErr != nil {
				return result, errors.Join(err, removeErr)
			}
		}
		return result, err
	}
	previous := r.manifest
	successful := append([]int64(nil), previous.Successful...)
	exists := false
	for _, id := range successful {
		if id == state.Revision {
			exists = true
		}
	}
	if !exists {
		successful = append(successful, state.Revision)
	}
	sort.Slice(successful, func(i, j int) bool { return successful[i] > successful[j] })
	if len(successful) > 5 {
		successful = successful[:5]
	}
	next := Manifest{Revision: state.Revision, Digest: hash, Successful: successful}
	for _, revision := range successful {
		if previous.requiresSuccessReceipt(revision) || revision == state.Revision && r.RequireSuccessReceipts {
			next.SuccessReceipts = append(next.SuccessReceipts, revision)
		}
	}
	data, err := json.Marshal(next)
	if err != nil {
		return result, err
	}
	// Persist the original successful apply receipt before committing the new
	// successful manifest. Replayed commands must return the original result
	// after restart.
	err = r.writeSuccessReceipt(hash, result)
	if err == nil {
		err = writeFile(filepath.Join(r.Directory, "current.json"), data)
	}
	if err != nil {
		result.Success = false
		result.Code = "persistence_failed"
		result.Message = "could not persist successful revision"
		if previous.Revision == 0 {
			return r.compensateFirstApply(ctx, update, revisionDir, result, err)
		}
		if restoreErr := update.Rollback(); restoreErr != nil {
			result.Code = "rollback_failed"
			return result, errors.Join(err, restoreErr)
		}
		if rollbackErr := r.restoreRevision(ctx, previous.Revision); rollbackErr != nil {
			result.Code = "rollback_failed"
			return result, errors.Join(err, rollbackErr)
		}
		result.RolledBack = true
		receipt, encodeErr := json.Marshal(Receipt{Digest: hash, Result: result})
		if encodeErr != nil {
			return result, encodeErr
		}
		if saveErr := writeFile(filepath.Join(revisionDir, "result.json"), receipt); saveErr != nil {
			return result, errors.New("failed to persist application failure result")
		}
		return result, errors.New("could not persist successful revision")
	}
	r.manifest = next
	r.restoreErr = nil
	committed = true
	triggerHostList = hasHostListDomains(state)
	if err := update.Commit(); err != nil {
		// The runtime, success receipt and manifest are already committed.
		// Report cleanup errors separately without changing the apply result.
		resultErr = fmt.Errorf("applied configuration but could not clean up rule set backups: %w", err)
	}
	r.renderedDigest = digest(rendered.Data)
	r.cleanupRuleSets(state, next.Successful)
	retained := map[int64]bool{}
	for _, id := range next.Successful {
		retained[id] = true
	}
	for _, id := range previous.Successful {
		if !retained[id] {
			path := filepath.Join(r.Directory, "revisions", strconv.FormatInt(id, 10))
			if err := os.RemoveAll(path); err != nil {
				return result, errors.Join(resultErr, fmt.Errorf("applied configuration but could not prune old revision: %w", err))
			}
		}
	}
	return result, resultErr
}

func (r *Reconciler) compensateFirstApply(ctx context.Context, update *rulesets.Update, revisionDir string, result core.ApplyResult, applyErr error) (core.ApplyResult, error) {
	undoCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	err := errors.Join(update.Rollback(), r.restoreRuntimeLocked(undoCtx, 0), os.RemoveAll(revisionDir))
	result.RolledBack = err == nil
	if err != nil {
		result.Code = "rollback_failed"
	}
	return result, errors.Join(applyErr, err)
}

// cleanupRuleSets removes rule set files that neither the new revision nor any
// retained successful revision references, so every rollback target keeps its
// files. Best effort: an unreadable retained revision keeps everything.
func (r *Reconciler) cleanupRuleSets(state desiredstate.State, successful []int64) {
	preparer, ok := r.Adapter.(core.RuleSetPreparer)
	if !ok {
		return
	}
	states := []desiredstate.State{state}
	for _, revision := range successful {
		if revision == state.Revision {
			continue
		}
		data, err := r.readRevision(revision)
		if err != nil {
			return
		}
		retained, err := desiredstate.Decode(data)
		if err != nil {
			return
		}
		states = append(states, retained)
	}
	preparer.CleanupRuleSets(states...)
}

// Cache render failures and explicit native rejections of immutable revisions.
func permanentFailure(code string, err error) bool {
	var rejected *core.ValidationRejectedError
	return code == "render_failed" || code == "validation_failed" && errors.As(err, &rejected)
}

// recordPermanentFailure stores a permanent failure receipt. The revision
// directory is left holding only result.json: any sealed desired or core
// snapshot from an earlier attempt is removed so no secret lingers, and a
// re-sent revision is answered from the cache without re-running.
func recordPermanentFailure(revisionDir, hash string, result core.ApplyResult) error {
	if err := os.RemoveAll(revisionDir); err != nil {
		return err
	}
	if err := os.MkdirAll(revisionDir, 0700); err != nil {
		return err
	}
	data, err := json.Marshal(Receipt{Digest: hash, Result: result})
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(revisionDir, "result.json"), data)
}

// restoreRevision starts a saved revision again. Integrity failures stay plain
// (they are fatal for the Agent); only rendering, starting and host-network
// failures are marked as ErrRuntimeRestore, because a core the operator
// installed cannot run them while the saved state itself is still sound.
func (r *Reconciler) restoreRevision(ctx context.Context, revision int64) error {
	data, err := r.readRevision(revision)
	if err != nil {
		return err
	}
	state, err := desiredstate.Decode(data)
	if err != nil {
		return err
	}
	if state.NodeID != r.NodeID || state.Revision != revision {
		return errors.New("saved revision identity mismatch")
	}
	retained := r.manifest
	retained.Revision, retained.Digest = revision, digest(data)
	if err := r.verifyRequiredSuccessReceipt(retained); err != nil {
		return err
	}
	rendered, err := r.Adapter.Render(ctx, state)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRuntimeRestore, err)
	}
	hostNetworkApplied := state.NeedsForcedEgress()
	if hostNetworkApplied {
		if err := r.applyHostNetwork(ctx, state); err != nil {
			return fmt.Errorf("%w: %w", ErrRuntimeRestore, err)
		}
	}
	if _, err := r.Adapter.Apply(ctx, rendered); err != nil {
		return fmt.Errorf("%w: %w", ErrRuntimeRestore, err)
	}
	// A failure rollback, a manual rollback and a startup restore all end here,
	// so the helper is driven to the restored revision as well.
	if !hostNetworkApplied {
		if err := r.applyHostNetwork(ctx, state); err != nil {
			return fmt.Errorf("%w: %w", ErrRuntimeRestore, err)
		}
	}
	r.renderedDigest = digest(rendered.Data)
	if revision == r.manifest.Revision {
		r.restoreErr = nil
	}
	return nil
}
func (r *Reconciler) Restore(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.anyCoreHold() || r.controlOnly {
		return core.ErrReleaseRecovery
	}
	if r.manifest.Revision == 0 {
		// Nothing is retained, so nothing may stay enforced either.
		return r.applyHostNetwork(ctx, desiredstate.State{})
	}
	data, err := r.readRevision(r.manifest.Revision)
	if err != nil {
		return err
	}
	if digest(data) != r.manifest.Digest {
		return errors.New("current revision checksum mismatch")
	}
	err = r.restoreRevision(ctx, r.manifest.Revision)
	if errors.Is(err, ErrRuntimeRestore) {
		r.restoreErr = err
	}
	return err
}

// RuntimeRestoreError reports a failed restore that a new revision can repair.
func (r *Reconciler) RuntimeRestoreError() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.restoreErr
}

func (r *Reconciler) Health(ctx context.Context) (core.HealthStatus, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.healthLocked(ctx)
}

func (r *Reconciler) healthLocked(ctx context.Context) (core.HealthStatus, error) {
	if err := errors.Join(r.startupErr, r.restoreErr); err != nil {
		return core.HealthStatus{CheckedAt: time.Now()}, err
	}
	return r.Adapter.Health(ctx)
}
func (r *Reconciler) Rollback(ctx context.Context, revision int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rollbackLocked(ctx, revision)
}

func (r *Reconciler) rollbackLocked(ctx context.Context, revision int64) error {
	if r.anyCoreHold() || r.controlOnly {
		return core.ErrReleaseRecovery
	}
	allowed := false
	for _, success := range r.manifest.Successful {
		if success == revision {
			allowed = true
		}
	}
	if !allowed {
		return errors.New("rollback target is not a retained successful revision")
	}
	data, err := r.readRevision(revision)
	if err != nil {
		return err
	}
	// Old empty-Core snapshots do not encode their original primary. Refuse an
	// ambiguous historical rollback after a primary removal instead of silently
	// routing that inbound through a different adapter. An explicit-core copy can
	// be published as a new revision after the required component is enabled.
	if inventory, err := configuration.ReadInventory(r.Directory, r.NodeID); err != nil {
		return err
	} else if inventory.PrimaryChangedRevision > 0 && revision <= inventory.PrimaryChangedRevision {
		state, err := desiredstate.Decode(data)
		if err != nil {
			return err
		}
		for _, in := range state.Inbounds {
			if in.Core == "" {
				return errors.New("historical empty-core rollback crosses a primary change")
			}
		}
	}
	next := r.manifest
	next.Revision = revision
	next.Digest = digest(data)
	manifest, err := json.Marshal(next)
	if err != nil {
		return err
	}
	previous := r.manifest.Revision
	if err := r.restoreRevision(ctx, revision); err != nil {
		if restoreErr := r.restoreRuntimeLocked(ctx, previous); restoreErr != nil {
			return errors.Join(err, restoreErr)
		}
		return err
	}
	if err := writeFile(filepath.Join(r.Directory, "current.json"), manifest); err != nil {
		if restoreErr := r.restoreRuntimeLocked(ctx, previous); restoreErr != nil {
			return errors.Join(err, restoreErr)
		}
		return err
	}
	r.manifest = next
	r.restoreErr = nil
	return nil
}

func (r *Reconciler) restoreRuntimeLocked(ctx context.Context, revision int64) error {
	if revision > 0 {
		return r.restoreRevision(ctx, revision)
	}
	// The empty state enforces nothing, so the helper clears the table. A core
	// that did not stop keeps serving its configuration and still needs its rules.
	if err := core.ResetAdapter(r.Adapter); err != nil {
		return err
	}
	return r.applyHostNetwork(ctx, desiredstate.State{})
}
func (r *Reconciler) readRevision(revision int64) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(r.Directory, "revisions", strconv.FormatInt(revision, 10), "desired.json.enc"))
	if err != nil {
		return nil, err
	}
	return r.vault.Open(data)
}

func writeFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".revision-*")
	if err != nil {
		return err
	}
	temporary := file.Name()
	defer os.Remove(temporary)
	if err := file.Chmod(0600); err != nil {
		file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	var renameErr error
	for attempt := 0; attempt < 6; attempt++ {
		renameErr = os.Rename(temporary, path)
		if renameErr == nil {
			// Flush the directory entry so a crash cannot lose the rename of
			// current.json or a revision result. No-op on Windows.
			return vault.SyncDir(filepath.Dir(path))
		}
		time.Sleep(time.Duration(attempt+1) * 10 * time.Millisecond)
	}
	return renameErr
}

func (r *Reconciler) ensureCurrentManifest() error {
	path := filepath.Join(r.Directory, "current.json")
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if r.manifest.Revision != 0 {
		return errors.New("current manifest is missing for a committed revision")
	}
	data, err := json.Marshal(Manifest{})
	if err != nil {
		return err
	}
	return writeFile(path, data)
}
