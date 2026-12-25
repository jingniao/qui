package control

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"proxycontrol/internal/agent/rulesets"
	"proxycontrol/internal/agent/systemupdate"
	"proxycontrol/pkg/contracts/tcpprobe"
	"runtime"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/protobuf/types/known/timestamppb"
	"proxycontrol/internal/agent/agenthost"
	"proxycontrol/internal/agent/capability"
	"proxycontrol/internal/agent/collector"
	"proxycontrol/internal/agent/configuration"
	"proxycontrol/internal/agent/core"
	"proxycontrol/internal/agent/core/gost"
	"proxycontrol/internal/agent/core/nginx"
	"proxycontrol/internal/agent/hostlist"
	"proxycontrol/internal/agent/identity"
	"proxycontrol/internal/agent/lifecycle"
	"proxycontrol/internal/agent/reconcile"
	"proxycontrol/internal/agent/spool"
	"proxycontrol/internal/agent/storage"
	"proxycontrol/internal/agent/supervisor"
	"proxycontrol/internal/platform/config"
	access "proxycontrol/pkg/contracts/access"
	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/agentstorage"
	"proxycontrol/pkg/contracts/desiredstate"
	"proxycontrol/pkg/contracts/scheduler"
	"proxycontrol/pkg/contracts/traffic"
)

// NewRuntime, when set, overrides the proxy core adapter the Agent runs. It is
// a test seam owned by the agent wiring: production leaves it nil and the Agent
// builds the real Xray or sing-box adapter from CoreName and CorePath.
var NewRuntime func(nodeID, directory string) core.Runtime

func transport(c config.Agent, enrolled bool, retainedNode ...string) (*tls.Config, error) {
	result, err := c.TLS.ServerTrustConfig(c.ServerName)
	if err != nil {
		return nil, err
	}
	if enrolled {
		loadPair := func() (tls.Certificate, error) {
			if len(retainedNode) > 0 {
				return identity.LoadKeyPairForNode(filepath.Join(c.DataDirectory, "identity"), retainedNode[0])
			}
			return identity.LoadKeyPair(filepath.Join(c.DataDirectory, "identity"))
		}
		pair, err := loadPair()
		if err != nil {
			return nil, err
		}
		result.Certificates = []tls.Certificate{pair}
		result.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			current, err := loadPair()
			return &current, err
		}
	}
	return result, nil
}

func Enroll(ctx context.Context, c config.Agent, token, version string) (resultErr error) {
	if err := c.Validate(); err != nil {
		return err
	}
	active, err := agenthost.Active(c.DataDirectory)
	if err != nil {
		return err
	}
	if active {
		return errors.New("cannot enroll over supervised Agent state")
	}
	supervisor, err := lifecycle.TrySupervisor(c.DataDirectory)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, supervisor.Close()) }()
	owner, err := lifecycle.Try(c.DataDirectory)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, owner.Close()) }()
	c.DataDirectory = owner.Directory()
	directory := filepath.Join(c.DataDirectory, "identity")
	_, loadErr := identity.Load(directory)
	if loadErr != nil && !errors.Is(loadErr, os.ErrNotExist) {
		return loadErr
	}
	tlsConfig, err := transport(c, false)
	if err != nil {
		return err
	}
	controlDigest, err := identity.EnrollmentControlDigest(c.ControlAddress, c.ServerName, c.TLS.ClientCA)
	if err != nil {
		return err
	}
	tokenDigest := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(token))))
	if found, err := identity.ResumeEnrollmentResult(ctx, c.DataDirectory, tokenDigest, controlDigest); found || err != nil {
		return err
	}
	if loadErr == nil {
		return errors.New("node is already enrolled")
	}
	if err := identity.PrepareEnrollmentAttempt(ctx, c.DataDirectory, tokenDigest, controlDigest); err != nil {
		return err
	}
	csr, err := identity.CSR(directory)
	if err != nil {
		return err
	}
	connection, err := grpc.NewClient(c.ControlAddress, grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig)))
	if err != nil {
		return err
	}
	defer connection.Close()
	timeout, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	hostname, err := os.Hostname()
	if err != nil {
		return err
	}
	result, err := pb.NewAgentControlClient(connection).Enroll(timeout, &pb.EnrollRequest{EnrollmentToken: strings.TrimSpace(token), CsrPem: csr, Hostname: hostname, OperatingSystem: runtime.GOOS + "/" + runtime.GOARCH, AgentVersion: version})
	if err != nil {
		return fmt.Errorf("enrollment failed: %w", err)
	}
	if result == nil || result.ExpiresAt == nil || result.ExpiresAt.CheckValid() != nil {
		return errors.New("登记结果缺原有效期，保留私钥")
	}
	if err := identity.RetainEnrollmentResult(ctx, c.DataDirectory, tokenDigest, controlDigest, result.NodeId, result.CertificatePem, result.CaPem, result.ExpiresAt.AsTime()); err != nil {
		return err
	}
	found, err := identity.ResumeEnrollmentResult(ctx, c.DataDirectory, tokenDigest, controlDigest)
	if err != nil {
		return err
	}
	if !found {
		return errors.New("已保存原登记结果不可读，保留材料")
	}
	return nil
}

func Run(ctx context.Context, c config.Agent, logger *slog.Logger, versions ...string) error {
	return run(ctx, c, logger, nil, versions...)
}

// RunWithStartup reports local readiness only after restoring the retained
// configuration and checking its actual core. Central reachability is not a
// readiness requirement: nodes must keep working while the panel is offline.
type Startup struct {
	NodeID                string
	Revision              int64
	AllowDegraded         bool
	AgentUpdates          bool
	AgentRecovery         bool
	ControlOnly           bool
	ConnectionFormats     bool
	SuccessReceiptFormats bool
	Ready                 func(string, int64, bool) error
}

func RunWithStartup(ctx context.Context, c config.Agent, logger *slog.Logger, startup Startup, version string) error {
	if startup.Ready == nil || startup.NodeID == "" || startup.Revision < 0 || startup.ControlOnly && (!startup.AllowDegraded || !startup.AgentRecovery) {
		return errors.New("managed Agent requires a startup confirmation")
	}
	return run(ctx, c, logger, &startup, version)
}

// startupRestoreNonFatal reports whether a failure to restore the retained
// revision at startup leaves the control connection usable. A held release and
// an unconfirmed core exit already keep the Agent alive, and a retained revision
// the installed core cannot run is repaired by the next revision the panel
// sends, so none of them may end the worker before it reaches the panel. Only
// the manager.Restore site uses this: the core-installation repair must stay
// fatal, because it leaves the core-update hold in place when it fails.
func startupRestoreNonFatal(err error) bool {
	return errors.Is(err, core.ErrReleaseRecovery) || errors.Is(err, core.ErrCoreStopUnconfirmed) || errors.Is(err, reconcile.ErrRuntimeRestore)
}

func restoreOrdinaryStartup(ctx context.Context, manager *reconcile.Reconciler, queueErr error, repair func() error, logger *slog.Logger) error {
	if queueErr != nil {
		logger.Error("telemetry queue unavailable; proxy remains blocked; control connection continues", "error", manager.BlockStartup(queueErr))
		return nil
	}
	if err := repair(); err != nil {
		return err
	}
	if err := manager.Restore(ctx); err != nil {
		if !startupRestoreNonFatal(err) {
			return fmt.Errorf("restore previous core configuration: %w", err)
		}
		if errors.Is(err, reconcile.ErrRuntimeRestore) {
			logger.Error("retained revision could not be restored; control connection continues", "error", err)
		} else {
			logger.Error("proxy remains stopped pending release recovery or core exit confirmation; control connection continues")
		}
	}
	return nil
}

func managedStartupHealth(ctx context.Context, manager *reconcile.Reconciler, controlOnly, allowDegraded bool) (bool, error) {
	startupErr := manager.StartupError()
	healthy := !controlOnly && startupErr == nil
	if manager.Current() > 0 {
		health, err := manager.Health(ctx)
		if err != nil || !health.Healthy {
			healthy = false
			if !allowDegraded && startupErr == nil {
				return false, errors.Join(errors.New("managed Agent core is not ready"), err)
			}
		}
	}
	return healthy, nil
}

func run(ctx context.Context, c config.Agent, logger *slog.Logger, startup *Startup, versions ...string) (resultErr error) {
	if err := c.Validate(); err != nil {
		return err
	}
	if startup == nil {
		active, err := agenthost.Active(c.DataDirectory)
		if err != nil {
			return err
		}
		if active {
			return errors.New("Agent supervision is active; start through the configured executable entrypoint")
		}
	}
	owner, err := lifecycle.Try(c.DataDirectory)
	if err != nil {
		return err
	}
	// Registered first, released last: a replacement cannot open state until
	// every worker and the core have stopped and the durable queue is closed.
	defer func() { resultErr = errors.Join(resultErr, owner.Close()) }()
	c.DataDirectory = owner.Directory()
	state, err := identity.Load(filepath.Join(c.DataDirectory, "identity"))
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("node is not enrolled; use --enroll --token-file with its one-time enrollment code")
	}
	if err != nil {
		return err
	}
	agentVersion := "dev"
	if startup != nil && startup.NodeID != state.NodeID {
		return errors.New("managed Agent node identity mismatch")
	}
	if len(versions) > 0 {
		agentVersion = versions[0]
	}
	storageContract := agentstorage.Current(agentVersion)
	requiredStorage, _, err := storage.Check(c.DataDirectory, state.NodeID, storageContract)
	if err != nil {
		return err
	}
	tlsConfig, err := transport(c, true, state.NodeID)
	if err != nil {
		return err
	}
	connection, err := grpc.NewClient(c.ControlAddress, grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig)), grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: 20 * time.Second, Timeout: 10 * time.Second}))
	if err != nil {
		return err
	}
	defer func() { connection.Close() }()
	configuration.Remember(c)
	inventory, err := configuration.ReadInventory(c.DataDirectory, state.NodeID)
	if err != nil {
		return err
	}
	configuredCores, err := inventory.Merge(c)
	if err != nil {
		return err
	}
	startupTransfer := inspectStartupHandover(ctx, c, state.NodeID)
	primary := configuration.PrimaryCore(configuredCores)
	c.CoreName, c.CorePath = primary.Name, primary.Path
	if _, err := storage.Ensure(c.DataDirectory, state.NodeID, storageContract); err != nil {
		return err
	}
	if c.CoreName == "" && requiredStorage.Formats.Configuration.Write < 6 {
		if startup != nil {
			return errors.New("fallback_incompatible: the supervisor did not activate core-optional configuration")
		}
		if err := agenthost.CheckCoreOptionalActivation(ctx, c.DataDirectory, state.NodeID, agentVersion); err != nil {
			return fmt.Errorf("fallback_incompatible: cannot activate core-optional configuration: %w", err)
		}
		requiredStorage, err = storage.ActivateCoreOptionalFormat(c.DataDirectory, state.NodeID, storageContract)
		if err != nil {
			return err
		}
	}
	installation, err := openCoreInstallation(ctx, c, state.NodeID)
	if err != nil {
		return fmt.Errorf("load installed core release: %w", err)
	}
	defer installation.Close()
	if installation != nil && installation.path != "" {
		c.CorePath = installation.path
	}
	var adapter core.Runtime
	if !startupTransfer.attempt {
		if err := recoverCoreInventory(c.DataDirectory, state.NodeID, inventory, configuredCores, coreRuntime); err != nil {
			return err
		}
	}
	extraInstallations := map[string]*coreInstallation{}
	extraConfigs := map[string]config.Agent{}
	if NewRuntime == nil {

		for i, entry := range configuredCores {
			if entry.Name == c.CoreName {
				continue
			}
			cfg := c
			cfg.CoreName, cfg.CorePath = entry.Name, entry.Path
			installed, err := openCoreInstallation(ctx, cfg, state.NodeID)
			if err != nil {
				return err
			}
			extraInstallations[entry.Name] = installed
			extraConfigs[entry.Name] = cfg
			defer installed.Close()
			if installed != nil && installed.path != "" {
				configuredCores[i].Path = installed.path
			}
		}
	}
	if NewRuntime != nil {
		adapter = NewRuntime(state.NodeID, filepath.Join(c.DataDirectory, "runtime"))
	} else {
		runtimes := []core.Runtime{}
		for _, entry := range configuredCores {
			directory := filepath.Join(c.DataDirectory, "runtime", entry.Name)
			if entry.Name == c.CoreName {
				entry.Path = c.CorePath
			}
			runtime, err := coreRuntime(state.NodeID, directory, entry.Name, entry.Path)
			if err != nil {
				return err
			}
			runtimes = append(runtimes, runtime)
		}
		adapter, err = core.NewMultiRuntime(runtimes...)
		if err != nil {
			return err
		}
		if startupTransfer.attempt && startupTransfer.err == nil {
			multi := adapter.(*core.MultiRuntime)
			for _, name := range core.CoreNames() {
				material, retained := startupTransfer.materials[name]
				if retained && multi.Component(name) == nil {
					runtime, err := coreRuntime(state.NodeID, filepath.Join(c.DataDirectory, "runtime", name), name, material.ExecutablePath)
					if err != nil {
						return err
					}
					if err := multi.AddStartupRuntime(runtime); err != nil {
						return err
					}
				}
			}
		}
	}
	coreClosed := false
	handoverExitReady := false
	var coreUpdateHeld func() bool
	var drainCollector func(context.Context) error
	closeCore := func() {
		if !coreClosed {
			coreClosed = true
			if handoverExitReady && resultErr == nil {
				detached, err := closeForHandover(ctx, c, state.NodeID, startup != nil, adapter, drainCollector, coreUpdateHeld())
				resultErr = errors.Join(resultErr, err)
				if detached {
					return
				}
			}
			resultErr = errors.Join(resultErr, adapter.Close())
		}
	}
	defer closeCore()
	controlOnly := startup != nil && startup.ControlOnly
	// A managed Worker can never take the release-history locks its supervisor
	// holds, so it does not prove activation itself: the supervisor raises the
	// storage floors before starting it, and an unraised floor is a refusal here.
	checkFloorRaise := func(check func(context.Context, string, string, string) error) error {
		if startup != nil {
			return errors.New("the supervisor did not raise the storage format")
		}
		return check(ctx, c.DataDirectory, state.NodeID, agentVersion)
	}
	// Raising the durable core-run lifetime marker ABI would strand an older
	// fallback image if that image cannot read the new write. Raise the floor only
	// after every retained image (original baseline, current and previous signed
	// installations) and the running program have proven they can read it. A
	// control-only worker is itself possibly an older image and must never write an
	// unreadable floor.
	if controlOnly {
		logger.Info("control-only worker: core accounting format floor left unchanged")
	} else if requiredStorage.Formats.CoreAccounting.Write >= agentstorage.CoreAccountingFormat {
		// The floor already writes the current ABI; every retained image was proven
		// readable when it was raised, so no per-start probe is needed.
	} else if err := checkFloorRaise(agenthost.CheckCoreAccountingActivation); err != nil {
		// The retained fallback images cannot read the newer marker ABI. Preserve
		// the old write declaration, do not raise the floor and do not open a data
		// plane. When the supervisor negotiated a degraded/recovery start the node
		// stays manageable through control-only; otherwise refuse, so a fallback
		// image is never stranded by an irreversible write.
		if startup == nil || !startup.AllowDegraded || !startup.AgentRecovery {
			return fmt.Errorf("core accounting format cannot be raised safely: %w", err)
		}
		logger.Warn("core accounting format floor cannot be raised; starting control-only", "error", err)
		controlOnly = true
	} else if _, err := storage.ActivateCoreAccountingFormat(c.DataDirectory, state.NodeID, storageContract); err != nil {
		return err
	}
	if NewRuntime == nil && !controlOnly {
		if requiredStorage.Formats.Configuration.Write < 4 {
			if err := checkFloorRaise(agenthost.CheckMultiCoreActivation); err != nil {
				return fmt.Errorf("multi-core format cannot be raised safely: %w", err)
			}
			if _, err := storage.ActivateCoreInventoryFormats(c.DataDirectory, state.NodeID, storageContract); err != nil {
				return err
			}
		}
	}
	if NewRuntime == nil && !controlOnly && primary.Name != "" && inventory.Primary == "" {
		inventory.Primary = primary.Name
		if err := configuration.WriteInventory(c.DataDirectory, inventory); err != nil {
			return err
		}
	}
	newManager := reconcile.New
	if controlOnly {
		newManager = reconcile.NewControlOnly
	}
	manager, err := newManager(c.DataDirectory, state.NodeID, adapter)
	if err != nil {
		return err
	}
	coreUpdateHeld = manager.CoreUpdateHeld
	// The enforced-source helper lives in the node's own state directory and is
	// driven with a fixed argument list; it is absent on installs that predate
	// the feature, which the Reconciler treats as "nothing to enforce".
	manager.HostNetworkDirectory = filepath.Join(c.DataDirectory, "host-network")
	manager.ControlAddress = c.ControlAddress
	if manager.HostNetworkDirectory != "" {
		resolver, err := hostlist.NewResolver(filepath.Join(manager.HostNetworkDirectory, "host-list-cache.json"), nil)
		if err != nil {
			return fmt.Errorf("load host destination list cache: %w", err)
		}
		manager.HostList = resolver
	}
	if startup != nil && startup.Revision != manager.Current() {
		return errors.New("managed Agent retained revision mismatch")
	}
	manager.RequireSuccessReceipts = startup == nil || startup.SuccessReceiptFormats
	if manager.RequireSuccessReceipts {
		manager.PrepareStorage = func(ctx context.Context, desired desiredstate.State) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := activateInventoryFormats(c.DataDirectory, state.NodeID, storageContract, desired, func() error { return checkFloorRaise(agenthost.CheckMultiCoreActivation) }); err != nil {
				return err
			}
			_, err := storage.ActivateSuccessReceiptFormat(c.DataDirectory, state.NodeID, storageContract)
			return err
		}
	}
	// Preserve the queue format while any retained image cannot read the new
	// authenticated delivery ledger. Managed workers use the supervisor's floor.
	if !controlOnly && requiredStorage.Formats.Spool.Write < agentstorage.TrafficDeliveryFormat {
		if err := checkFloorRaise(agenthost.CheckTrafficDeliveryActivation); err != nil {
			logger.Info("traffic receipt retirement not activated; keeping rollback-readable spool format", "error", err)
		} else {
			requiredStorage, err = storage.ActivateTrafficDeliveryFormat(c.DataDirectory, state.NodeID, storageContract)
			if err != nil {
				return err
			}
		}
	}
	telemetryQueue, queueErr := spool.OpenBound(ctx, filepath.Join(c.DataDirectory, "spool"), state.NodeID, 0, filepath.Join(state.Directory, "spool-store.json.enc"), nil)
	if queueErr == nil && requiredStorage.Formats.Spool.Write >= agentstorage.TrafficDeliveryFormat {
		if err := telemetryQueue.PrepareTrafficDelivery(ctx); err != nil {
			telemetryQueue.Close()
			return err
		}
	}
	hooks := core.RuntimeHooks{}
	var collectorStatus func() *pb.CollectorStatus
	if queueErr == nil {
		defer func() { resultErr = errors.Join(resultErr, telemetryQueue.Close()) }()
		hooks.EnableStats = true
		hooks.TrafficSink = telemetryQueue.SaveTraffic
		runtimeCollector, err := collector.NewRuntime(telemetryQueue, logger)
		if err != nil {
			return err
		}
		collectorCtx, collectorCancel := context.WithCancel(context.Background())
		go runtimeCollector.Run(collectorCtx)
		drainCollector = func(ctx context.Context) error { collectorCancel(); return runtimeCollector.Drain(ctx) }
		// Cancel and join the collector on every path, including the
		// core-start failures below, so its goroutine never outlives run.
		defer func() { collectorCancel(); runtimeCollector.Wait() }()
		hooks.AccessSink = runtimeCollector.Submit
		hooks.AccessRejected = runtimeCollector.Reject
		collectorStatus = runtimeCollector.Status
		defer closeCore()
	}
	adapter.ConfigureRuntime(hooks)
	if startupTransfer.attempt {
		if installation != nil && installation.state != nil && coreInstallationPending(*installation.state) {
			startupTransfer.err = errors.Join(startupTransfer.err, core.ErrReleaseRecovery, errors.New("primary core installation is pending"))
		}
		for name, installed := range extraInstallations {
			if installed != nil && installed.state != nil && coreInstallationPending(*installed.state) {
				startupTransfer.err = errors.Join(startupTransfer.err, core.ErrReleaseRecovery, fmt.Errorf("%s core installation is pending", name))
			}
		}
		if queueErr != nil {
			startupTransfer.err = errors.Join(startupTransfer.err, queueErr)
		}
		if err := startupTransfer.restore(ctx, c, state.NodeID, manager); err != nil {
			logger.Error("core handover blocked; control connection continues", "error", err)
		}
	} else if err := restoreOrdinaryStartup(ctx, manager, queueErr, func() error {
		// Only a held release and an unconfirmed core exit survive here: on a
		// refused restore RepairCoreRollback returns before releasing the hold, so
		// exiting lets the respawn retry the repair and self-heal from the previous
		// core image, which already ran this revision.
		if err := repairCoreInstallation(ctx, c, installation, manager); err != nil {
			if !errors.Is(err, core.ErrReleaseRecovery) && !errors.Is(err, core.ErrCoreStopUnconfirmed) {
				return fmt.Errorf("roll back interrupted core installation: %w", err)
			}
			logger.Error("proxy remains stopped pending core exit confirmation; control connection continues")
		}
		for name, installed := range extraInstallations {
			if err := repairCoreInstallation(ctx, extraConfigs[name], installed, manager); err != nil {
				return fmt.Errorf("repair %s installation: %w", name, err)
			}
			installed.Close()
		}
		return nil
	}, logger); err != nil {
		return err
	}
	installation.Close()
	supervisorCtx, supervisorCancel := context.WithCancel(ctx)
	supervisorDone := make(chan struct{})
	go func() { defer close(supervisorDone); supervisor.Run(supervisorCtx, adapter, manager, logger) }()
	defer func() { supervisorCancel(); <-supervisorDone }()
	statsCtx, statsCancel := context.WithCancel(ctx)
	statsDone := make(chan struct{})
	go func() {
		defer close(statsDone)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-statsCtx.Done():
				return
			case <-ticker.C:
				if !adapter.SupportsAccountTelemetry() {
					continue
				}
				if err := adapter.SampleTraffic(statsCtx); err != nil && statsCtx.Err() == nil {
					logger.Error("traffic sample could not be persisted")
				}
			}
		}
	}()
	defer func() { statsCancel(); <-statsDone }()
	hostListTrigger := make(chan struct{}, 1)
	manager.OnHostListCommit = func() {
		select {
		case hostListTrigger <- struct{}{}:
		default:
		}
	}
	hostListCtx, hostListCancel := context.WithCancel(ctx)
	hostListDone := make(chan struct{})
	go func() {
		defer close(hostListDone)
		ticker := time.NewTicker(hostlist.RefreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-hostListCtx.Done():
				return
			case <-ticker.C:
			case <-hostListTrigger:
			}
			if err := manager.RefreshHostList(hostListCtx); err != nil && hostListCtx.Err() == nil {
				logger.Warn("host destination list refresh failed", "error", err)
			}
		}
	}()
	defer func() { hostListCancel(); <-hostListDone }()
	// The capabilities are detected after the startup repair, so they describe
	// the core that is actually installed. The core update worker shares the
	// holder and replaces it whenever an update changes that core.
	detected, detectErr := adapter.DetectCapabilities(ctx)
	if detectErr != nil {
		logger.Info("proxy core not available", "error", detectErr)
	}
	capabilities := newCapabilityState(detected)
	updates, err := newCoreUpdates(ctx, c, state.NodeID, manager, capabilities, adapter.DetectCapabilities)
	if err != nil {
		return err
	}
	updates.agentVersion = agentVersion
	defer updates.Close()
	var agentUpdates *agentUpdates
	if startup != nil && startup.AgentUpdates {
		agentUpdates, err = newAgentUpdates(ctx, c, state.NodeID, startup.AgentRecovery)
		if err != nil {
			return err
		}
	}
	client := pb.NewAgentControlClient(connection)
	version := "dev"
	if len(versions) > 0 {
		version = versions[0]
	}
	handoverExitReady = queueErr == nil && manager.StartupError() == nil
	if startup != nil {
		healthy, err := managedStartupHealth(ctx, manager, controlOnly, startup.AllowDegraded)
		if err != nil {
			return err
		}
		if err := startup.Ready(state.NodeID, manager.Current(), healthy); err != nil {
			if manager.StartupError() == nil {
				return err
			}
			logger.Error("worker readiness refused; control connection continues", "error", errors.Join(manager.StartupError(), err))
		}
	}
	sampler := capability.NewSampler(c.DataDirectory)
	sampler.CollectorStatus = collectorStatus
	if sources, ok := adapter.(interface {
		TrafficSourceStatus() *pb.TrafficSourceStatus
	}); ok {
		sampler.TrafficSourceStatus = sources.TrafficSourceStatus
	}
	renew := renewalCheck(state, func() pb.AgentControlClient { return pb.NewAgentControlClient(connection) })
	retry := time.Second
	for ctx.Err() == nil {
		streamContext, cancel := context.WithCancel(ctx)
		err := session(streamContext, client, state, logger, sampler, capabilities, version, manager, adapter, telemetryQueue, updates, agentUpdates, renew)
		cancel()
		if errors.Is(err, errCertificateRenewed) {
			connection.Close()
			connection, err = grpc.NewClient(c.ControlAddress, grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig)), grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: 20 * time.Second, Timeout: 10 * time.Second}))
			if err != nil {
				return err
			}
			client = pb.NewAgentControlClient(connection)
			retry = time.Second
			continue
		}
		if ctx.Err() != nil {
			break
		}
		logger.Warn("control channel disconnected; retaining local state", "error", err, "retry_after", retry.String())
		timer := time.NewTimer(retry)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
		retry = min(30*time.Second, retry*2)
	}
	return nil
}

const certificateRescanInterval = 5 * time.Minute

type inventoryWatch struct {
	last string
}

func (w *inventoryWatch) changed(files []*pb.CertificateFileSummary) bool {
	d := capability.InventoryDigest(files)
	if w.last == "" {
		w.last = d
		return false
	}
	if w.last != d {
		w.last = d
		return true
	}
	return false
}

func session(ctx context.Context, client pb.AgentControlClient, state *identity.State, logger *slog.Logger, sampler *capability.Sampler, capabilities *capabilityState, version string, manager *reconcile.Reconciler, healthSource interface {
	OutboundHealth() map[string]scheduler.Health
}, telemetryQueue *spool.Spool, updates *coreUpdates, agents *agentUpdates, renewals ...func(context.Context) (bool, error)) (sessionErr error) {
	stream, err := client.Connect(ctx)
	if err != nil {
		return err
	}
	defer stream.CloseSend()
	sources := &sourceWatch{logger: logger}
	type packet struct {
		message *pb.ServerMessage
		err     error
	}
	incoming := make(chan packet, 1)
	go func() {
		for {
			message, err := stream.Recv()
			select {
			case incoming <- packet{message: message, err: err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	receive := func() (*pb.ServerMessage, error) {
		select {
		case received := <-incoming:
			return received.message, received.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	messageID, err := newID()
	if err != nil {
		return err
	}
	detected := capabilities.Snapshot()
	// Device gating is node-level: the Hello flag is set when any enabled core
	// gates, not only when the primary one does. A GOST primary still limits
	// devices on its Xray or sing-box inbounds, and only the per-core flags of
	// the capability report stay per core.
	deviceGates := detected.GetDeviceGateSupported()
	for _, core := range detected.GetCores() {
		deviceGates = deviceGates || core.GetDeviceGateSupported()
	}
	deliveryState := spool.TrafficDeliveryState{}
	retirementCapable := telemetryQueue != nil && telemetryQueue.TrafficDeliverySupported()
	if retirementCapable {
		var err error
		deliveryState, err = telemetryQueue.TrafficDeliveryState(ctx)
		if err != nil {
			return err
		}
	}
	systemClient := systemupdate.New(filepath.Dir(state.Directory), state.NodeID)
	systemProbe := systemClient.Probe(ctx, manager.Current())
	if err := stream.Send(&pb.AgentMessage{NodeId: state.NodeID, MessageId: messageID, Timestamp: timestamppb.Now(), Payload: &pb.AgentMessage_Hello{Hello: &pb.Hello{TrafficRetirementSupported: retirementCapable, TrafficQueueId: deliveryState.QueueID, TrafficConfirmedSeq: uint64(deliveryState.Confirmed), TrafficIssuedSeq: uint64(deliveryState.Issued), NodeTrafficSupported: true, MultiCoreSupported: detected.GetMultiCoreSupported(), GostCoreSupported: gost.Supported(), NginxCoreSupported: nginx.Supported(), LastAckedSequence: state.LastAcked, AgentVersion: version, TcpProbeSupported: true, HealthCheckSupported: true, CoreRestartSupported: true, DeviceGateSupported: deviceGates, BudgetRetirementSupported: false, CoreUpdateSupported: updates != nil, AgentUpdateSupported: agents != nil, AgentSystemUpdateSupported: systemProbe.Supported, AgentSystemUpdateError: systemProbe.Reason, AgentBootstrapVersion: systemProbe.BootstrapVersion, AgentRecoverySupported: agents != nil && agents.recovery}}}); err != nil {
		return err
	}
	welcome, err := receive()
	if err != nil {
		return err
	}
	if welcome.NodeId != state.NodeID || welcome.GetWelcome() == nil {
		return errors.New("invalid Welcome")
	}
	trafficRetirement := welcome.GetWelcome().TrafficRetirementSupported
	if deliveryState.Active && !trafficRetirement {
		return errors.New("panel no longer supports the active traffic delivery queue; restore matching panel")
	}
	if trafficRetirement {
		if telemetryQueue == nil {
			return errors.New("traffic delivery queue missing")
		}
		if err := telemetryQueue.EnableTrafficDelivery(ctx); err != nil {
			return err
		}
	}
	sequence := welcome.GetWelcome().LastAcceptedSequence
	if sequence >= uint64(1<<63-1) {
		return errors.New("central sequence is outside the usable persistent range")
	}
	if sequence < state.LastAcked {
		return errors.New("central state is older than persisted agent state")
	}
	if err := state.Save(sequence); err != nil {
		return err
	}
	if err := agenthost.SaveCataloguePort(filepath.Dir(state.Directory), welcome.GetWelcome().AgentCataloguePort); err != nil {
		return err
	}
	deviceGate := func(message *pb.ServerMessage) {
		if message.NodeId != state.NodeID || !welcome.GetWelcome().DeviceGateSupported {
			return
		}
		if target, ok := healthSource.(interface {
			SetDeviceGate(context.Context, []byte) error
		}); ok {
			if target.SetDeviceGate(ctx, message.GetDeviceGateCommand().RequestJson) != nil {
				logger.Warn("device gate failed open")
			}
		}
	}
	healthResults := []*pb.HealthCheckResult{}
	removalResults := updates.pendingRemovals()
	removeCore := func(message *pb.ServerMessage) {
		command := message.GetRemoveCoreCommand()
		if message.NodeId == state.NodeID && command != nil {
			removalResults = append(removalResults, updates.removeCore(ctx, command))
		}
	}
	tuningReplies := make(chan *pb.TuningResult, 1)
	tuningBusy := false
	tuningCommand := func(message *pb.ServerMessage) {
		if message.NodeId != state.NodeID || message.GetTuningCommand() == nil || tuningBusy {
			return
		}
		tuningBusy = true
		go func() {
			result := applyTuning(ctx, message.GetTuningCommand())
			select {
			case tuningReplies <- result:
			case <-ctx.Done():
			}
		}()
	}
	probeReplies := make(chan *pb.TCPProbeResult, 1)
	probeCtx, cancelProbes := context.WithCancel(ctx)
	defer cancelProbes()
	probeID := ""
	var lastProbe *pb.TCPProbeResult
	probe := func(message *pb.ServerMessage) {
		command := message.GetTcpProbeCommand()
		if message.NodeId != state.NodeID || command == nil || command.Id == "" || probeID != "" {
			return
		}
		probeID = command.Id
		if lastProbe != nil && lastProbe.Id == command.Id {
			probeReplies <- lastProbe
			return
		}
		go func() {
			result := tcpprobe.Run(probeCtx, command)
			select {
			case probeReplies <- result:
			case <-probeCtx.Done():
			}
		}()
	}
	var lastHealthResult *pb.HealthCheckResult
	healthCheck := func(command *pb.HealthCheckCommand) {
		if lastHealthResult != nil && lastHealthResult.Id == command.Id && lastHealthResult.Revision == command.Revision {
			if len(healthResults) == 0 {
				healthResults = append(healthResults, lastHealthResult)
			}
			return
		}
		result := performHealthCheck(ctx, command, manager.Current(), healthSource, welcome.GetWelcome().HealthCheckSupported)
		if result.Healthy && manager.Current() != command.Revision {
			result.Healthy = false
			result.Code = "revision_changed"
		}
		lastHealthResult = result
		healthResults = append(healthResults, result)
	}
	results := []*pb.ApplyResult{}
	agentResults := []*pb.AgentUpdateResult{}
	agentUpdate := func(message *pb.ServerMessage) error {
		if agents == nil || !welcome.GetWelcome().AgentUpdateSupported || message.NodeId != state.NodeID {
			return errors.New("Agent update not negotiated")
		}
		result, err := agents.submit(message.GetAgentUpdateCommand(), welcome.GetWelcome().AgentRecoverySupported)
		if err != nil {
			return err
		}
		if result != nil {
			agentResults = append(agentResults, result...)
		}
		return nil
	}
	var updateReplies <-chan *pb.CoreUpdateResult
	if updates != nil {
		updateReplies = updates.results
	}
	update := func(message *pb.ServerMessage) error {
		if updates == nil || !welcome.GetWelcome().CoreUpdateSupported || message.NodeId != state.NodeID {
			return errors.New("core update not negotiated")
		}
		return updates.submit(message.GetCoreUpdateCommand())
	}
	type preparedApply struct {
		key     string
		desired desiredstate.State
		files   *rulesets.Update
		err     error
	}
	prepareCtx, cancelPrepare := context.WithCancel(ctx)
	preparedReplies := make(chan preparedApply, 1)
	preparing := false
	var applyQueue []preparedApply
	pendingApplies := map[string]bool{}
	startPrepare := func() {
		if preparing || len(applyQueue) == 0 {
			return
		}
		prepared := applyQueue[0]
		applyQueue = applyQueue[1:]
		preparing = true
		go func() {
			prepared.files, prepared.err = manager.PrepareRuleSets(prepareCtx, prepared.desired)
			preparedReplies <- prepared
		}()
	}
	defer func() {
		cancelPrepare()
		if preparing {
			prepared := <-preparedReplies
			sessionErr = errors.Join(sessionErr, prepared.files.Rollback())
		}
	}()
	finishApply := func(prepared preparedApply) {
		preparing = false
		delete(pendingApplies, prepared.key)
		result := &pb.ApplyResult{Revision: prepared.desired.Revision}
		if prepared.err != nil {
			err := errors.Join(prepared.err, prepared.files.Rollback())
			result.Code = "apply_failed"
			if errors.Is(err, rulesets.ErrUnavailable) {
				result.Code = rulesets.Code
			}
			result.FailureReason = failureReason(core.ApplyResult{Code: "rule_set_prepare_failed"}, prepared.err)
			logger.Warn("rule set preparation failed", "revision", prepared.desired.Revision, "error", err)
		} else {
			applied, err := manager.ApplyPrepared(ctx, prepared.desired, prepared.files)
			result.Success, result.RolledBack, result.Code = applied.Success, applied.RolledBack, applied.Code
			if err != nil {
				if result.Code == "" {
					result.Code = "apply_failed"
				}
				logger.Warn("apply failed", "revision", prepared.desired.Revision, "code", result.Code, "error", err)
			}
			result.FailureReason = failureReason(applied, err)
		}
		results = append(results, result)
		startPrepare()
	}
	apply := func(command *pb.ApplyCommand) {
		key := string(command.DesiredStateJson)
		if pendingApplies[key] {
			return
		}
		desired, err := desiredstate.Decode(command.DesiredStateJson)
		result := &pb.ApplyResult{Revision: desired.Revision, Code: "compile_failed", FailureReason: "decode"}
		if err == nil {
			if _, ok := manager.Adapter.(core.RuleSetPreparer); ok {
				pendingApplies[key] = true
				applyQueue = append(applyQueue, preparedApply{desired: desired, key: key})
				startPrepare()
				return
			}
			applied, applyErr := manager.Apply(ctx, desired)
			result.FailureReason = failureReason(applied, applyErr)
			result.Success = applied.Success
			result.RolledBack = applied.RolledBack
			result.Code = applied.Code
			if applyErr != nil && result.Code == "" {
				result.Code = "apply_failed"
			}
			if applyErr != nil {
				logger.Warn("apply failed", "revision", desired.Revision, "code", result.Code, "error", applyErr)
			}
		}
		results = append(results, result)
	}
	rollback := func(command *pb.RollbackCommand) {
		var success bool
		var code string
		if command.Core != "" {
			if !welcome.GetWelcome().MultiCoreSupported || !command.RestartCurrent || command.Revision != manager.Current() {
				code = "core_scope_unsupported"
			} else {
				success, code, _ = manager.RestartCoreCommand(ctx, command.CommandId, command.Revision, command.Core)
			}
		} else if command.RestartCurrent {
			if welcome.GetWelcome().CoreRestartSupported {
				success, code, _ = manager.RestartCommand(ctx, command.CommandId, command.Revision)
			} else {
				code = "restart_unsupported"
			}
		} else {
			success, code, _ = manager.RollbackCommand(ctx, command.CommandId, command.Revision)
		}
		results = append(results, &pb.ApplyResult{Revision: command.Revision, CommandId: command.CommandId, Core: command.Core, Success: success, Code: code})
	}
	var send func(*pb.AgentMessage) error
	send = func(message *pb.AgentMessage) error {
		accessBatchID := ""
		trafficBatchID := ""
		if payload := message.GetAccessBatch(); payload != nil {
			batch, err := access.DecodeBatch(payload.BatchJson)
			if err != nil {
				return err
			}
			accessBatchID = batch.ID
		}
		if payload := message.GetTrafficBatch(); payload != nil {
			batch, err := traffic.Decode(payload.BatchJson)
			if err != nil {
				return err
			}
			trafficBatchID = batch.ID
			if trafficRetirement {
				d, err := telemetryQueue.TrafficEnvelope(ctx, batch.ID)
				if err != nil {
					return err
				}
				payload.QueueId = d.QueueID
				payload.DeliverySeq = uint64(d.Sequence)
			}
		}
		if sequence >= uint64(1<<63-1) {
			return errors.New("persistent message sequence exhausted")
		}
		sequence++
		message.NodeId = state.NodeID
		message.Sequence = sequence
		message.Timestamp = timestamppb.Now()
		var err error
		message.MessageId, err = newID()
		if err != nil {
			return err
		}
		if err := stream.Send(message); err != nil {
			return err
		}
		var response *pb.ServerMessage
		for {
			response, err = receive()
			if err != nil {
				return err
			}
			if response.GetTcpProbeCommand() != nil {
				probe(response)
				continue
			}
			if response.GetRemoveCoreCommand() != nil {
				removeCore(response)
				continue
			}
			if response.GetTuningCommand() != nil {
				tuningCommand(response)
				continue
			}
			if response.GetDeviceGateCommand() != nil {
				deviceGate(response)
				continue
			}
			if command := response.GetHealthCheckCommand(); command != nil {
				if response.NodeId != state.NodeID {
					return errors.New("health node mismatch")
				}
				healthCheck(command)
				continue
			}
			if response.GetRollbackCommand() != nil {
				rollback(response.GetRollbackCommand())
				continue
			}
			if response.GetCoreUpdateCommand() != nil {
				if err := update(response); err != nil {
					return err
				}
				continue
			}
			if response.GetAgentSystemUpdateCommand() != nil {
				if !welcome.GetWelcome().AgentSystemUpdateSupported || response.NodeId != state.NodeID {
					return errors.New("system update was not negotiated")
				}
				if err := systemClient.Submit(response.GetAgentSystemUpdateCommand(), manager.Current()); err != nil {
					if recordErr := systemClient.SubmissionError(response.GetAgentSystemUpdateCommand(), err); recordErr != nil {
						return errors.Join(err, recordErr)
					}
				}
				continue
			}
			if response.GetAgentUpdateCommand() != nil {
				if err := agentUpdate(response); err != nil {
					return err
				}
				continue
			}
			if response.GetApplyCommand() != nil {
				apply(response.GetApplyCommand())
				continue
			}
			break
		}
		if response.NodeId != state.NodeID || response.GetAck() == nil || response.GetAck().AgentSequence != sequence {
			return errors.New("invalid sequence acknowledgment")
		}
		ack := response.GetAck()
		if data := ack.AgentSystemUpdateAckJson; len(data) > 0 {
			if err := systemClient.Acknowledge(data); err != nil {
				return err
			}
		}
		if ack.AccessBatchId != accessBatchID || ack.TrafficBatchId != trafficBatchID {
			return errors.New("acknowledgment does not match the sent telemetry identity")
		}
		if (accessBatchID != "" || trafficBatchID != "") && telemetryQueue == nil {
			return errors.New("telemetry queue unavailable before acknowledgment persistence")
		}
		if err := state.Save(sequence); err != nil {
			return err
		}
		if accessBatchID != "" {
			if response.GetAck().AccessBatchId != accessBatchID {
				return errors.New("invalid access batch acknowledgement")
			}
			if telemetryQueue == nil {
				return errors.New("access queue unavailable")
			}
			return telemetryQueue.Ack(ctx, accessBatchID, message.GetAccessBatch().BatchJson)
		}
		if trafficBatchID != "" {
			if response.GetAck().TrafficBatchId != trafficBatchID {
				return errors.New("invalid traffic acknowledgement")
			}
			if telemetryQueue == nil {
				return errors.New("traffic queue unavailable")
			}
			if trafficRetirement && (ack.TrafficQueueId != message.GetTrafficBatch().QueueId || ack.TrafficDeliverySeq != message.GetTrafficBatch().DeliverySeq) {
				return errors.New("traffic acknowledgment delivery identity mismatch")
			}
			if err := telemetryQueue.AckTraffic(ctx, trafficBatchID, message.GetTrafficBatch().BatchJson); err != nil {
				return err
			}
			if trafficRetirement {
				d, err := telemetryQueue.TrafficDeliveryState(ctx)
				if err != nil {
					return err
				}
				return send(&pb.AgentMessage{Payload: &pb.AgentMessage_TrafficConfirmation{TrafficConfirmation: &pb.TrafficConfirmation{QueueId: d.QueueID, ConfirmedSeq: uint64(d.Confirmed)}}})
			}
			return nil
		}
		return nil
	}
	if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_Capabilities{Capabilities: reportCapabilities(sampler, capabilities, manager.HostNetworkDirectory)}}); err != nil {
		return err
	}
	logger.Info("node control connected", "node_id", state.NodeID)
	interval := time.Duration(welcome.GetWelcome().HeartbeatIntervalSeconds) * time.Second
	if interval < time.Second || interval > time.Minute {
		return errors.New("invalid heartbeat interval")
	}
	certWatch := &inventoryWatch{}
	if h := sampler.HostInfo(); h != nil {
		certWatch.changed(h.CertificateFiles)
	}
	certRescan := time.NewTicker(certificateRescanInterval)
	defer certRescan.Stop()
	hostLists := &hostListReporter{}
heartbeatLoop:
	for ctx.Err() == nil {
		for len(removalResults) > 0 {
			if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_RemoveCoreResult{RemoveCoreResult: removalResults[0]}}); err != nil {
				return err
			}
			if err := updates.acknowledgeRemoval(removalResults[0]); err != nil {
				return err
			}
			if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_Capabilities{Capabilities: reportCapabilities(sampler, capabilities, manager.HostNetworkDirectory)}}); err != nil {
				return err
			}
			removalResults = removalResults[1:]
		}
		for len(healthResults) > 0 {
			if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_HealthCheckResult{HealthCheckResult: healthResults[0]}}); err != nil {
				return err
			}
			healthResults = healthResults[1:]
		}
		{
			for {
				event, err := systemClient.Next()
				if err != nil {
					return err
				}
				if event == nil {
					break
				}
				if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_AgentSystemUpdateEvent{AgentSystemUpdateEvent: event}}); err != nil {
					return err
				}
				if len(event.ResultJson) > 0 && !systemProbe.Supported {
					return errors.New("system update completed; reconnecting to probe the independent root service")
				}
			}
		}
		for len(agentResults) > 0 {
			if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_AgentUpdateResult{AgentUpdateResult: agentResults[0]}}); err != nil {
				return err
			}
			agentResults = agentResults[1:]
		}
		for updates != nil {
			// The pending list belongs to the worker, so a result the panel
			// never acknowledged is sent again here instead of disappearing
			// with the session that lost it.
			updates.collect()
			result := updates.next()
			if result == nil {
				break
			}
			if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_CoreUpdateResult{CoreUpdateResult: result}}); err != nil {
				// A result the panel refuses for good would fail every
				// later session the same way; only that rejection counts.
				if coreUpdateResultRejected(err) {
					updates.rejected(logger)
				}
				return err
			}
			updates.acknowledged()
			if source, ok := healthSource.(core.Runtime); ok {
				if fresh, err := source.DetectCapabilities(ctx); err == nil {
					// Publish and remember the core that now runs, so a later
					// session does not report the version from process start.
					capabilities.Store(fresh)
					if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_Capabilities{Capabilities: reportCapabilities(sampler, capabilities, manager.HostNetworkDirectory)}}); err != nil {
						return err
					}
				}
			}
		}
		for len(results) > 0 {
			if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_Capabilities{Capabilities: reportCapabilities(sampler, capabilities, manager.HostNetworkDirectory)}}); err != nil {
				return err
			}
			result := results[0]
			if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_ApplyResult{ApplyResult: result}}); err != nil {
				return err
			}
			results = results[1:]
		}
		if len(renewals) > 0 {
			renewed, err := renewals[0](ctx)
			if err != nil {
				logger.Warn("node certificate renewal failed; retaining current identity")
			}
			if renewed {
				return errCertificateRenewed
			}
		}
		heartbeat := sampler.Heartbeat()
		heartbeat.SpoolStatus = sampleSpoolStatus(ctx, telemetryQueue)
		heartbeat.CurrentRevision = manager.Current()
		heartbeat.SuccessfulRevision = manager.Current()
		heartbeat.SourceAddressStatus = sources.status(manager)
		heartbeat.HostListStatus = hostLists.status(manager, logger)
		reportCoreHealth(ctx, heartbeat, manager, capabilities.Snapshot().CoreName)
		var connectionSample []byte
		// The panel keeps live counts for its in-memory connection view only; the
		// source is the core's own upstream statistics, so a core that is not
		// running or not healthy reports nothing (plan D2: observed, never
		// invented).
		if heartbeat.GetCoreHealthy() {
			if source, ok := healthSource.(interface{ CoreStartedAt() time.Time }); ok && runtime.GOOS == "linux" {
				if started := source.CoreStartedAt(); !started.IsZero() {
					heartbeat.CoreStartedAt = timestamppb.New(started)
				}
			}
			if source := connectionReader(healthSource); source != nil {
				sample, err := source(ctx)
				if err == nil && sample.NodeID == state.NodeID && sample.Revision == heartbeat.CurrentRevision && sample.Validate() == nil {
					if !welcome.GetWelcome().DeviceGateSupported {
						sample.ObservationContractVersion = 0
						sample.DeviceGateSupported = false
						for i := range sample.Accounts {
							sample.Accounts[i].AddressKeys = nil
							sample.Accounts[i].AddressesMeasured = false
						}
					}
					connectionSample, err = json.Marshal(sample)
					if err == nil {
						measured := true
						heartbeat.ActiveConnectionsMeasured = &measured
						heartbeat.ActiveConnections = sample.Connections
						heartbeat.ActiveConnectionsScope = sample.Scope
						heartbeat.ActiveConnectionsObservedAt = timestamppb.New(sample.ObservedAt)
					}
				}
			}
		}
		// Node traffic totals are the only traffic a sing-box node can report
		// (plan D5). A core that cannot report them, or is not running, leaves
		// the heartbeat fields unset: the panel then shows the total as unknown.
		if source, ok := healthSource.(interface {
			NodeTrafficTotals(context.Context) (uint64, uint64, error)
		}); ok {
			if upload, download, err := source.NodeTrafficTotals(ctx); err == nil {
				heartbeat.UploadBytes, heartbeat.DownloadBytes = upload, download
			}
		}
		if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_Heartbeat{Heartbeat: heartbeat}}); err != nil {
			return err
		}
		connectionStatus := &pb.ConnectionStatus{SnapshotJson: connectionSample}
		if welcome.GetWelcome().MultiCoreSupported {
			connectionStatus.Cores = coreConnectionStatuses(ctx, healthSource, heartbeat.CurrentRevision, welcome.GetWelcome().DeviceGateSupported)
		}
		if len(connectionSample) > 0 || len(connectionStatus.Cores) > 0 {
			if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_ConnectionStatus{ConnectionStatus: connectionStatus}}); err != nil {
				return err
			}
		}
		statuses := healthSource.OutboundHealth()
		if len(statuses) > 0 {
			batch := &pb.OutboundHealthBatch{}
			for id, status := range statuses {
				batch.Items = append(batch.Items, &pb.OutboundHealth{OutboundId: id, Healthy: status.Healthy, LatencyMs: status.LatencyMS, CheckedAt: timestamppb.New(status.CheckedAt)})
			}
			if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_OutboundHealth{OutboundHealth: batch}}); err != nil {
				return err
			}
		}
		// An apply that ran while an earlier message of this round awaited its
		// acknowledgment has switched the cores, and the collectors already
		// report the new revision. Send its result before that telemetry: a
		// panel that refuses batches for a revision it has not seen confirmed
		// would otherwise close the stream and the result would be lost.
		for len(results) > 0 {
			result := results[0]
			if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_ApplyResult{ApplyResult: result}}); err != nil {
				return err
			}
			results = results[1:]
		}
		trafficCount, accessCount := 0, 0
		if telemetryQueue != nil {
			for ; trafficCount < 8; trafficCount++ {
				batch, retried, err := telemetryQueue.PendingTrafficForPeer(ctx, welcome.GetWelcome().NodeTrafficSupported)
				if err != nil {
					logger.Error("traffic queue read failed")
					break
				}
				if batch == nil {
					break
				}
				if retried {
					// Quarantine is a cool-down, not a verdict: the batch the
					// panel rejected comes back once nothing else is pending.
					logger.Info("retrying quarantined traffic batch after cool-down", "batch_id", batch.ID)
				}
				data, err := json.Marshal(batch)
				if err != nil {
					return err
				}
				if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_TrafficBatch{TrafficBatch: &pb.TrafficBatch{BatchJson: data}}}); err != nil {
					// A batch the panel rejects deterministically is retried by
					// every later session, which would also block the access
					// batches behind it. Count the rejection and quarantine the
					// head once it repeats; the batch itself is kept on disk.
					if trafficRejected(err) {
						quarantined, rejectErr := telemetryQueue.RejectTraffic(ctx, batch.ID)
						if rejectErr != nil {
							logger.Error("traffic rejection could not be recorded", "error", rejectErr)
						} else if quarantined {
							logger.Error("traffic batch quarantined after repeated rejection", "batch_id", batch.ID)
						}
					}
					return err
				}
			}
			for ; accessCount < 8; accessCount++ {
				batch, retried, err := telemetryQueue.PendingRetry(ctx)
				if err != nil {
					logger.Error("telemetry queue read failed")
					break
				}
				if batch == nil {
					break
				}
				if retried {
					logger.Info("retrying quarantined access batch after cool-down", "batch_id", batch.ID)
				}
				data, err := json.Marshal(batch)
				if err != nil {
					return err
				}
				if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_AccessBatch{AccessBatch: &pb.AccessBatch{BatchJson: data}}}); err != nil {
					// Same defence as for traffic batches: a batch the panel
					// keeps rejecting is quarantined, not retried forever.
					if trafficRejected(err) {
						quarantined, rejectErr := telemetryQueue.RejectAccess(ctx, batch.ID)
						if rejectErr != nil {
							logger.Error("access rejection could not be recorded", "error", rejectErr)
						} else if quarantined {
							logger.Error("access batch quarantined after repeated rejection", "batch_id", batch.ID)
						}
					}
					return err
				}
			}
		}
		wait := interval
		if trafficCount == 8 || accessCount == 8 {
			// Drain backlog without extra heartbeat-interval waits after a full round.
			wait = 0
		}
		timer := time.NewTimer(wait)
	waitForHeartbeat:
		for {
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-certRescan.C:
				timer.Stop()
				if h := sampler.HostInfo(); h != nil && certWatch.changed(h.CertificateFiles) {
					if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_Capabilities{Capabilities: reportCapabilities(sampler, capabilities, manager.HostNetworkDirectory)}}); err != nil {
						return err
					}
				}
				continue heartbeatLoop
			case prepared := <-preparedReplies:
				timer.Stop()
				finishApply(prepared)
				continue heartbeatLoop
			case result := <-probeReplies:
				// A probe result is a single message: the panel dispatches the
				// next queued probe in reply to it. Keep the heartbeat timer so
				// probes do not trigger extra heartbeat rounds.
				lastProbe = result
				probeID = ""
				if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_TcpProbeResult{TcpProbeResult: result}}); err != nil {
					return err
				}
				continue waitForHeartbeat
			case result := <-tuningReplies:
				timer.Stop()
				tuningBusy = false
				if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_TuningResult{TuningResult: result}}); err != nil {
					return err
				}
				if err := send(&pb.AgentMessage{Payload: &pb.AgentMessage_Capabilities{Capabilities: reportCapabilities(sampler, capabilities, manager.HostNetworkDirectory)}}); err != nil {
					return err
				}
				continue heartbeatLoop
			case result := <-updateReplies:
				timer.Stop()
				// Sent at the top of the next iteration, where the pending head is
				// delivered.
				updates.push(result)
				continue heartbeatLoop
			case received := <-incoming:
				if received.err == nil && received.message.GetApplyCommand() != nil && pendingApplies[string(received.message.GetApplyCommand().DesiredStateJson)] {
					continue waitForHeartbeat
				}
				if received.err != nil {
					timer.Stop()
					return received.err
				}
				if received.message.GetTcpProbeCommand() != nil {
					probe(received.message)
					continue waitForHeartbeat
				}
				timer.Stop()
				if received.message.GetRemoveCoreCommand() != nil {
					removeCore(received.message)
					continue heartbeatLoop
				}
				if received.message.GetTuningCommand() != nil {
					tuningCommand(received.message)
					continue heartbeatLoop
				}
				if received.message.GetDeviceGateCommand() != nil {
					deviceGate(received.message)
					continue heartbeatLoop
				}
				if command := received.message.GetHealthCheckCommand(); command != nil {
					if received.message.NodeId != state.NodeID {
						return errors.New("health node mismatch")
					}
					healthCheck(command)
					continue heartbeatLoop
				}
				if received.message.GetRollbackCommand() != nil {
					rollback(received.message.GetRollbackCommand())
					continue heartbeatLoop
				}
				if received.message.GetCoreUpdateCommand() != nil {
					if err := update(received.message); err != nil {
						return err
					}
					continue heartbeatLoop
				}
				if received.message.GetAgentSystemUpdateCommand() != nil {
					if !welcome.GetWelcome().AgentSystemUpdateSupported || received.message.NodeId != state.NodeID {
						return errors.New("system update was not negotiated")
					}
					if err := systemClient.Submit(received.message.GetAgentSystemUpdateCommand(), manager.Current()); err != nil {
						if recordErr := systemClient.SubmissionError(received.message.GetAgentSystemUpdateCommand(), err); recordErr != nil {
							return errors.Join(err, recordErr)
						}
					}
					continue waitForHeartbeat
				}
				if received.message.GetAgentUpdateCommand() != nil {
					if err := agentUpdate(received.message); err != nil {
						return err
					}
					continue heartbeatLoop
				}
				if received.message.GetApplyCommand() != nil {
					apply(received.message.GetApplyCommand())
					continue heartbeatLoop
				}
				return errors.New("unexpected server message between heartbeats")
			case <-timer.C:
				break waitForHeartbeat
			}
		}
	}
	return ctx.Err()
}

// maxReportedHostListDomains caps each list in HostListStatus so heartbeats
// stay bounded even when a server list configures up to MaxHostListDomains.
const maxReportedHostListDomains = 64

// hostListReporter builds HostListStatus for each heartbeat. A read failure is
// logged once per distinct error instead of on every heartbeat.
type hostListReporter struct{ lastError string }

func (h *hostListReporter) status(manager *reconcile.Reconciler, logger *slog.Logger) *pb.HostListStatus {
	revision, pending, failed, ok, err := manager.HostListStatus()
	if err != nil {
		if err.Error() != h.lastError {
			h.lastError = err.Error()
			logger.Warn("host destination list status unavailable", "revision", revision, "error", err)
		}
		return nil
	}
	h.lastError = ""
	if !ok {
		return nil
	}
	if len(pending) > maxReportedHostListDomains {
		pending = pending[:maxReportedHostListDomains]
	}
	if len(failed) > maxReportedHostListDomains {
		failed = failed[:maxReportedHostListDomains]
	}
	return &pb.HostListStatus{
		Revision: revision,
		Pending:  pending,
		Failed:   failed,
	}
}

// Never send raw process output, paths or configuration to the panel.
func failureReason(applied core.ApplyResult, err error) string {
	if applied.Success {
		return ""
	}
	data, err := json.Marshal(core.FailureDetail(applied, err))
	if err != nil {
		slog.Error("could not encode deployment diagnostic", "error", err)
		return "unknown"
	}
	return string(data)
}
