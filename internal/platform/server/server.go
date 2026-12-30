package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"proxycontrol/internal/platform/readtiming"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"proxycontrol/internal/panel/access"
	"proxycontrol/internal/panel/auth"
	"proxycontrol/internal/panel/certificate"
	"proxycontrol/internal/panel/connections"
	"proxycontrol/internal/panel/dashboard"
	"proxycontrol/internal/panel/deployment"
	"proxycontrol/internal/panel/node"
	"proxycontrol/internal/panel/notification"
	"proxycontrol/internal/panel/policy"
	"proxycontrol/internal/panel/portal"
	"proxycontrol/internal/panel/proxy"
	"proxycontrol/internal/panel/statistics"
	"proxycontrol/internal/panel/subscription"
	"proxycontrol/internal/panel/subscription/availability"
	"proxycontrol/internal/panel/subscription/format"
	"proxycontrol/internal/panel/subscription/importer"
	"proxycontrol/internal/panel/subscription/rules"
	"proxycontrol/internal/panel/subscription/source"
	"proxycontrol/internal/panel/subscription/source/published"
	"proxycontrol/internal/panel/system"
	backupArchive "proxycontrol/internal/panel/system/backup"
	"proxycontrol/internal/panel/user"
	"proxycontrol/internal/platform/config"
	"proxycontrol/internal/platform/db"
	"proxycontrol/internal/platform/events"
	"proxycontrol/internal/platform/httpapi"
	"proxycontrol/internal/platform/pki"
	"proxycontrol/internal/platform/vault"
	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
	"proxycontrol/pkg/contracts/release"
)

type Server struct {
	restoreStartup      func(context.Context) error
	Config              config.Panel
	Database            *sql.DB
	Logger              *slog.Logger
	HTTP                *http.Server
	httpMux             *http.ServeMux
	GRPC                *grpc.Server
	health              *health.Server
	Authority           *pki.Authority
	accessRepository    *access.Repository
	trafficService      *access.Service
	statistics          *statistics.Service
	nodeRepository      *node.Repository
	deployments         *deployment.Repository
	relayCleanup        *deployment.RelayCleanupDeployer
	tunnelPublications  *proxy.Service
	agentReleases       *deployment.AgentReleases
	tunnelFinalizeWake  chan struct{}
	readPool            *sql.DB
	retentionWake       chan struct{}
	backupWake          chan struct{}
	backupService       *system.BackupService
	preparedTLS         bool
	systemHandler       *system.Handler
	authService         *auth.Service
	quotaDeployer       *quotaDeployer
	certificates        *certificate.Service
	certificateDeployer *certificateDeployer
	latencyScheduler    *node.LatencyScheduler
	cycleScheduler      *cycleScheduler
	importStore         *importer.Store
	connectionStore     *connections.Store
	connectionObserver  *user.ConnectionObserver
	deviceObserver      *user.DeviceObserver
	admission           admission
	sourceRefresher     *policy.SourceRefresher
	notificationWorker  *notification.Worker
	operationRunner     *deployment.OperationRunner
	eventBus            *events.Bus
	runtimeSnapshots    *node.RuntimeSnapshots
	startedAt           time.Time
}

func New(c config.Panel, database *sql.DB, files fs.FS, logger *slog.Logger) (*Server, error) {
	return newServer(c, database, files, logger, false)
}

func newServer(c config.Panel, database *sql.DB, files fs.FS, logger *slog.Logger, existing bool) (app *Server, resultErr error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{Config: c, Database: database, Logger: logger, health: health.NewServer(), retentionWake: make(chan struct{}, 1), startedAt: time.Now().UTC()}
	// Display routes require a separate read-only pool; a broken pool must not
	// silently route them back behind the writer.
	readPool, err := db.OpenReadPool(context.Background(), c.Database, db.ReadPoolConnections)
	if err != nil {
		return nil, fmt.Errorf("open read-only database pool: %w", err)
	} else {
		s.readPool = readPool
	}
	// A construction that fails after this point must not leak the pool.
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, s.Close())
		}
	}()
	s.backupWake = make(chan struct{}, 1)
	loadAuthority := pki.LoadOrCreate
	if existing {
		loadAuthority = pki.LoadExisting
	}
	authority, err := loadAuthority(c.NodeIdentityDirectory)
	if err != nil {
		return nil, err
	}
	s.Authority = authority
	nodeRepository := &node.Repository{Database: database, AdviceSources: &serverAdviceSources{db: database}}
	var configurationVault *vault.Vault
	if existing {
		key, readErr := os.ReadFile(filepath.Join(c.NodeIdentityDirectory, "configuration.key"))
		if readErr != nil {
			return nil, readErr
		}
		configurationVault, err = vault.FromKey(key)
		clear(key)
	} else {
		configurationVault, err = vault.Open(filepath.Join(c.NodeIdentityDirectory, "configuration.key"))
	}
	if err != nil {
		return nil, err
	}
	nodeRepository.Vault = configurationVault
	users := &user.Repository{Database: database, Vault: configurationVault}
	deployments := &deployment.Repository{Database: database, Vault: configurationVault}
	s.nodeRepository = nodeRepository
	s.deployments = deployments
	s.accessRepository = &access.Repository{Database: database, Vault: configurationVault}
	// Display-only repositories are never passed to writers, quota reconciliation,
	// publication snapshot construction, or backup/restore mutations.
	displayNodes := &node.Repository{Database: s.readPool, Vault: configurationVault, AdviceSources: &serverAdviceSources{db: s.readPool}}
	displayUsers := &user.Repository{Database: s.readPool, Vault: configurationVault}
	displayDeployments := &deployment.Repository{Database: s.readPool, Vault: configurationVault}
	displayAccess := &access.Repository{Database: s.readPool, Vault: configurationVault}
	eventBus := &events.Bus{}
	s.eventBus = eventBus
	notifyDraft := func() { eventBus.Publish("proxy_draft", map[string]bool{"changed": true}) }
	nodeRepository.GroupsChanged = notifyDraft
	deployments.Queued = func(revision int64) { eventBus.Publish("deployment_status", map[string]int64{"revision": revision}) }
	runtimeSnapshots, err := node.NewRuntimeSnapshots(s.readPool, func(snapshot node.RuntimeSnapshot) { eventBus.Publish("node_runtime", snapshot) })
	if err != nil {
		return nil, fmt.Errorf("initialize runtime snapshots: %w", err)
	}
	liveness := node.NewLiveness(runtimeSnapshots.Changed)
	runtimeSnapshots.Liveness = liveness
	nodeRepository.Liveness = liveness
	displayNodes.Liveness = liveness
	s.runtimeSnapshots = runtimeSnapshots
	notify := func(id string) { eventBus.Publish("node_status", map[string]string{"nodeId": id}) }
	control := &node.Control{Liveness: liveness, Repository: nodeRepository, Authority: authority, Notify: notify, Runtime: runtimeSnapshots,
		HeartbeatNotify: func(id string) {
			eventBus.Publish("node_status", map[string]any{"nodeId": id, "inventoryChanged": false})
		},
		GuardTargetAlert: func(id, message string) {
			eventBus.Publish("system.alert", map[string]string{"alert": "sni_guard_target", "nodeId": id, "message": message})
		},
		GuardTargetRecovered: func(id, message string) {
			eventBus.Publish("system.alert", map[string]string{"alert": "sni_guard_target_recovered", "nodeId": id, "message": message})
		},
		GuardTargetDescribe: guardTargetDescriber(displayNodes, &proxy.Repository{Database: s.readPool, Vault: configurationVault}, s.Logger),
		Logger:              s.Logger, Deployment: deployments, DeploymentNotify: func(revision int64) { eventBus.Publish("deployment_status", map[string]int64{"revision": revision}) }}
	nodeRepository.IdentityInvalidated = control.Disconnect
	nodeRepository.RecoveryUpdates = deployments
	s.relayCleanup = deployment.NewRelayCleanupDeployer(deployments, nodeRepository, logger)
	control.Deployment = &relayCleanupControl{Repository: deployments, cleanup: s.relayCleanup}
	control.RecoveryRedeploy = func(ctx context.Context, id string) error {
		revision, err := deployments.RedeployPublished(ctx, id, "recovery")
		if err != nil {
			// redeploy_code is a short bounded column: the outcome is a fixed
			// code and the full error only reaches the log.
			switch {
			case errors.Is(err, deployment.ErrNodeBusy):
				return nodeRepository.FinishRecoveryRedeploy(ctx, id, 0, "pending", "")
			case errors.Is(err, deployment.ErrNothingPublished):
				return nodeRepository.FinishRecoveryRedeploy(ctx, id, 0, "not_needed", "")
			}
			s.Logger.Error("identity recovery redeploy failed", "node", id, "error", err)
			return nodeRepository.FinishRecoveryRedeploy(ctx, id, 0, "failed", "redeploy_failed")
		}
		if err := nodeRepository.FinishRecoveryRedeploy(ctx, id, revision, "queued", ""); err != nil {
			return err
		}
		eventBus.Publish("deployment_status", map[string]int64{"revision": revision})
		return nil
	}
	control.DashboardNotify = func() { eventBus.Publish("dashboard_status", map[string]bool{"changed": true}) }
	s.connectionStore = connections.NewStore(3 * node.HeartbeatInterval)
	s.connectionObserver = &user.ConnectionObserver{Repository: users, Nodes: nodeRepository, Store: s.connectionStore}
	control.Connections = s.connectionStore
	devices := &user.DeviceObserver{Repository: users, Nodes: nodeRepository, States: deployments, Store: s.connectionStore, Admission: &connections.Admission{}, Publish: eventBus.Publish}
	s.deviceObserver = devices
	control.DeviceGates = devices.Command
	control.GateChanges = devices.Subscribe
	control.ConnectionsRecorded = devices.Record
	s.trafficService = &access.Service{Repository: s.accessRepository, Snapshots: deployments, Users: users}
	control.AccessRecorder = s.trafficService
	options := []grpc.ServerOption{grpc.MaxRecvMsgSize(4 << 20), grpc.MaxSendMsgSize(4 << 20), grpc.MaxConcurrentStreams(32), grpc.UnaryInterceptor(node.UnaryAuthentication), grpc.StreamInterceptor(node.StreamAuthentication), grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 10 * time.Second}), grpc.KeepaliveParams(keepalive.ServerParameters{Time: 30 * time.Second, Timeout: 10 * time.Second})}
	if !c.Development {
		tlsConfig, err := c.TLS.ServerConfig()
		if err != nil {
			return nil, err
		}
		options = append(options, grpc.Creds(credentials.NewTLS(node.EnrollmentTLS(tlsConfig, authority.VerificationPEM()))))
	} else {
		loadServer := authority.DevelopmentServer
		if existing {
			loadServer = authority.ExistingDevelopmentServer
		}
		certificate, err := loadServer()
		if err != nil {
			return nil, err
		}
		roots := x509.NewCertPool()
		roots.AppendCertsFromPEM(authority.VerificationPEM())
		options = append(options, grpc.Creds(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{certificate}, ClientCAs: roots, ClientAuth: tls.VerifyClientCertIfGiven})))
	}
	s.GRPC = grpc.NewServer(options...)
	control.CoreUpdates = deployments
	control.AgentUpdates = deployments
	control.AgentSystemUpdates = deployments
	pb.RegisterAgentControlServer(s.GRPC, control)
	healthpb.RegisterHealthServer(s.GRPC, s.health)
	mux := http.NewServeMux()
	s.httpMux = mux
	systemRepository := &system.Repository{Database: database, Reader: s.readPool}
	control.Audit = systemRepository
	control.CataloguePort = func(ctx context.Context) uint32 {
		if endpoint, err := systemRepository.ReadInstallEndpoint(ctx); err == nil && endpoint.HTTPPort > 0 {
			return uint32(endpoint.HTTPPort)
		}
		if _, portStr, err := net.SplitHostPort(c.HTTPAddress); err == nil {
			if p, err := strconv.ParseUint(portStr, 10, 32); err == nil {
				return uint32(p)
			}
		}
		return 0
	}
	// Machine traffic keeps its days in the panel zone, read inside the same
	// transaction as the heartbeat; the node module never imports system.
	nodeRepository.Timezone = systemRepository.ReadTimezoneTx
	displayNodes.Timezone = systemRepository.ReadTimezoneTx
	// One format registry per process: the subscription handler renders through it,
	// the runtime policy validates the stored default against it, and it must be in
	// place before the startup read below.
	subscriptionFormats := subscription.DefaultFormats()
	systemRepository.SubscriptionFormats = subscriptionFormats.Known
	if _, err := systemRepository.ReadRuntimeSettings(context.Background()); err != nil {
		return nil, err
	}
	if _, err = release.PinnedKeys(release.EffectiveKeyPins(c.ReleaseKeys)); err != nil {
		return nil, err
	}
	nodeRepository.CertificateAudit = systemRepository
	s.backupService = &system.BackupService{Repository: systemRepository, Source: backupArchive.Source{Database: database, Config: c, ConfigurationVault: configurationVault}, Directory: filepath.Join(filepath.Dir(c.Database), "backups"), Notify: func() { eventBus.Publish("backup_status", map[string]bool{"changed": true}) }}
	s.accessRepository.Settings = systemRepository
	s.accessRepository.StorageThresholds = systemRepository
	authService := &auth.Service{Repository: &auth.Repository{Database: database, Reader: s.readPool}, Audit: systemRepository, Settings: systemRepository, SessionDuration: 24 * time.Hour}
	s.authService = authService
	// Warm the cached first-run and base-setting state, so requests never pay
	// for the lookup that prepareSetupToken has already done.
	if err := authService.RefreshSetupState(context.Background()); err != nil {
		logger.Warn("cached setup state unavailable at startup", "error", err)
	}
	if err := s.prepareSetupToken(); err != nil {
		return nil, err
	}
	trustedProxies, err := c.Server.ParsedTrustedProxies()
	if err != nil {
		return nil, err
	}
	authHandler := &auth.Handler{Service: authService, Secure: !c.Development, Logger: logger, TrustedProxies: trustedProxies}
	authHandler.Register(mux)
	(&system.ReleaseHandler{Repository: systemRepository, Auth: authHandler}).Register(mux)
	(&deployment.CoreUpdateHandler{Repository: deployments, Audit: systemRepository, Auth: authHandler}).Register(mux)
	(&deployment.AgentUpdateHandler{Repository: deployments, Catalogue: systemRepository, Auth: authHandler}).Register(mux)
	agentCatalogueDir := filepath.Join(filepath.Dir(c.Database), "releases", "agent-catalogue")
	agentReleases := &deployment.AgentReleases{
		Directory: agentCatalogueDir,
		Store:     systemRepository,
		Keys:      c.ReleaseKeys,
	}
	s.agentReleases = agentReleases
	(&deployment.AgentReleaseHandler{Releases: agentReleases, Auth: authHandler, Audit: systemRepository}).Register(mux)
	mux.Handle("GET /agent-catalogue/", deployment.CatalogueHandler(agentCatalogueDir))
	s.systemHandler = &system.Handler{Repository: systemRepository, Backups: s.backupService, PanelUpdate: &system.PanelUpdateService{CurrentVersion: Version}, BackupChanged: func() {
		eventBus.Publish("backup_status", map[string]bool{"changed": true})
		select {
		case s.backupWake <- struct{}{}:
		default:
		}
	}, Auth: authHandler, ActorName: func(ctx context.Context) string { return auth.Actor(ctx).Username }, ActorID: func(ctx context.Context) string { return auth.Actor(ctx).ID }, Logger: logger, BaseChanged: func() {
		eventBus.Publish("system_settings", map[string]bool{"changed": true})
		eventBus.Publish("dashboard_status", map[string]bool{"changed": true})
		// The platform name and timezone are part of every session answer.
		if err := authService.RefreshSetupState(context.Background()); err != nil {
			authService.InvalidateSetupState()
		}
	}, RetentionChanged: func() {
		select {
		case s.retentionWake <- struct{}{}:
		default:
		}
	}}
	s.systemHandler.Runtime = s.runtimeInfo
	s.systemHandler.Register(mux)
	// Certificates are requested, issued, renewed and stored by the panel itself.
	// No Cloudflare token or private key leaves it, and no Agent sees a
	// certificate until phase D2 references one from an inbound.
	s.certificates = certificate.NewService(&certificate.Repository{Database: database, Vault: configurationVault})
	s.certificates.Issuer = certificate.NewACMEIssuer()
	s.certificates.DNS = certificate.NewCloudflare("")
	s.certificates.Propagation = &certificate.DNSPropagator{}
	s.certificates.Audit = systemRepository
	s.certificates.Publish = eventBus.Publish
	s.certificates.Logger = logger
	(&certificate.Handler{Service: s.certificates, Auth: authHandler, Actor: func(ctx context.Context) string { return auth.Actor(ctx).Username }}).Register(mux)
	(&access.Handler{Repository: s.accessRepository, Auth: authHandler, Service: s.trafficService, Audit: systemRepository, BaseSettings: systemRepository}).Register(mux, &access.Handler{Repository: displayAccess, Auth: authHandler, BaseSettings: systemRepository})
	nodeHandler := &node.Handler{Repository: nodeRepository, Runtime: runtimeSnapshots, Audit: systemRepository, Auth: authHandler, Notify: notify, Authority: authority, Tasks: deployments, Disconnect: control.Disconnect, Certificates: s.certificates}
	nodeHandler.Install = s.installInfo
	nodeHandler.Register(mux, &node.Handler{Repository: displayNodes, Runtime: runtimeSnapshots, Auth: authHandler})
	nodeHandler.RegisterGroups(mux)
	proxyService := &proxy.Service{Repository: &proxy.Repository{Database: database, Vault: configurationVault, Certificates: s.certificates, DraftChanged: notifyDraft}, Nodes: nodeRepository, EntryGroups: nodeRepository}
	if err := proxyService.Repository.RebuildSubscriptionDependencies(context.Background()); err != nil {
		logger.Error("subscription route dependency rebuild failed", "error", err)
	}
	proxyService.RelayCleanupRequested = s.relayCleanup.Reconcile
	nodeRepository.RelayDeletion = proxyService
	proxyService.Deploy = &deployment.CanvasPublisher{Repository: deployments}
	s.tunnelPublications = proxyService
	s.tunnelFinalizeWake = make(chan struct{}, 1)
	deployments.BatchChanged = func() {
		select {
		case s.tunnelFinalizeWake <- struct{}{}:
		default:
		}
	}
	nodePolicyCapabilities := func(nodes *node.Repository) func(context.Context, string) ([]desiredstate.CoreKeywordCapability, error) {
		return func(ctx context.Context, nodeID string) ([]desiredstate.CoreKeywordCapability, error) {
			n, err := nodes.Get(ctx, nodeID)
			if err != nil {
				return nil, err
			}
			return node.KeywordCapabilities(node.EnabledCores(n.Capabilities)), nil
		}
	}
	policyService := &policy.Service{Repository: &policy.Repository{Database: database, Vault: configurationVault, ClientReferences: clientServiceReferences{}}, Nodes: nodeRepository, Users: users, Proxies: proxyService.Repository, Settings: systemRepository, NodeCapabilities: nodePolicyCapabilities(nodeRepository)}
	proxyService.Policies = policyService
	proxyService.Networks = policyService
	s.statistics = statistics.New(s.readPool, displayNodes)
	(&dashboard.Handler{Service: &dashboard.Service{Repository: &dashboard.Repository{Liveness: liveness, Database: s.readPool, Connections: s.connectionStore}, Nodes: displayNodes, Deployments: displayDeployments, Proxies: &proxy.Repository{Database: s.readPool, Vault: configurationVault}, Settings: systemRepository, Statistics: s.statistics}, ExchangeRates: &dashboard.ExchangeRateService{}, Auth: authHandler}).Register(mux)
	control.HealthRecorder = proxyService.Repository
	s.sourceRefresher = &policy.SourceRefresher{Repository: policyService.Repository, Fetcher: importer.Fetcher{Timeout: 15 * time.Second}, Vault: configurationVault}
	nodeHandler.OnEgressServiceSets = s.sourceRefresher.Kick
	(&policy.Handler{Service: policyService, Refresher: s.sourceRefresher, Auth: authHandler, Audit: systemRepository}).Register(mux)
	proxyHandler := &proxy.Handler{Service: proxyService, Auth: authHandler, Audit: systemRepository, Users: users}
	proxyHandler.OnEgressServiceSets = s.sourceRefresher.Kick
	proxyHandler.Register(mux)
	proxyHandler.RegisterGroups(mux)
	// Every user has exactly one access identity with one credential per allowed
	// protocol (plan 4.1). An upgrade (migration 0113), a restored older backup or
	// a protocol list edited elsewhere is brought in line here, before the quota
	// deployer's startup reconciliation publishes the nodes whose user access
	// surface now differs.
	if granted, err := users.GrantAllProtocols(context.Background()); err != nil {
		return nil, err
	} else if len(granted) > 0 {
		logger.Info("all protocols granted at startup", "users", len(granted))
	}
	if changed, err := users.EnsureAllAccessIdentities(context.Background()); err != nil {
		return nil, err
	} else if len(changed) > 0 {
		logger.Info("access identities updated at startup", "users", len(changed))
	}
	quotaState := user.NewQuotaState(users)
	if err := quotaState.Seed(context.Background()); err != nil {
		return nil, err
	}
	s.quotaDeployer = newQuotaDeployer(logger, users, quotaState, proxyService, nodeRepository, deployments, eventBus.Publish)
	s.quotaDeployer.record = systemRepository.Record
	// A renewed certificate reaches the nodes that serve it through an automatic
	// revision inside the Owner's deploy window.
	s.certificateDeployer = newCertificateDeployer(logger, s.certificates, deployments, s.nodeRepository, eventBus.Publish)
	s.certificateDeployer.record = systemRepository.Record
	s.certificateDeployer.location = func(ctx context.Context) (*time.Location, error) {
		base, err := systemRepository.ReadBase(ctx)
		if err != nil {
			return nil, err
		}
		return time.LoadLocation(base.Timezone)
	}
	s.certificates.Renewed = func(ctx context.Context, certificateID string) {
		notifyDraft()
		s.certificateDeployer.renewed(ctx, certificateID)
	}
	s.latencyScheduler = &node.LatencyScheduler{Repository: nodeRepository, Logger: logger}
	s.cycleScheduler = &cycleScheduler{users: users, nodes: nodeRepository, settings: systemRepository, quota: s.quotaDeployer, now: time.Now, publish: eventBus.Publish, refresh: runtimeSnapshots.Refresh}
	users.TrafficApplied = s.quotaDeployer.evaluate
	// A deploy or rollback re-publishes a stored revision verbatim, so the node's
	// user access surface is only known to be correct after the Deployment module
	// reports it applied.
	deployments.Applied = s.quotaDeployer.reconcileNode
	userHandler := &user.Handler{Repository: users, Auth: authHandler, Audit: systemRepository, Nodes: nodeRepository, QuotaChanged: s.quotaDeployer.evaluateUser, ExpiryRenewed: s.quotaDeployer.renewExpiry, AccessRemoved: s.quotaDeployer.accessRemoved, AccessChanged: s.quotaDeployer.accessChanged, Observations: s.connectionObserver, Devices: devices}
	userHandler.Register(mux, &user.Handler{Repository: displayUsers, Auth: authHandler,
		Observations: &user.ConnectionObserver{Repository: displayUsers, Nodes: displayNodes, Store: s.connectionStore},
		Devices:      &user.DeviceObserver{Repository: displayUsers, Nodes: displayNodes, States: displayDeployments, Store: s.connectionStore, Admission: devices.Admission},
	})
	// A saved or deleted node group changes which inbounds its granted users
	// may reach, so their credentials follow through the same scheduler.
	nodeHandler.GroupAccessChanged = s.quotaDeployer.groupAccessChanged
	// The subscription path only reads users, nodes and published state, and a
	// snapshot that lags a just-committed write is acceptable there. Pointing
	// those reads at the read-only pool keeps /sub responsive while the single
	// writer connection is busy.
	subscriptionReads := s.readPool
	subscriptionUsers := *users
	subscriptionUsers.Database = subscriptionReads
	subscriptionNodes := *nodeRepository
	subscriptionNodes.Database = subscriptionReads
	subscriptionPublished := *deployments
	subscriptionPublished.Database = subscriptionReads
	subscriptionService := &subscription.Service{
		Repository:     &subscription.Repository{Database: database, Reader: s.readPool, Vault: configurationVault},
		Availability:   &availability.Store{Liveness: liveness, Database: subscriptionReads, Vault: configurationVault},
		Users:          &subscriptionUsers,
		CandidateUsers: &subscriptionUsers,
		Sources:        source.NewRegistry(&published.Source{Users: &subscriptionUsers, Nodes: &subscriptionNodes, Published: &subscriptionPublished, Relays: &published.RelayStore{Database: subscriptionReads}, CanvasEntries: &proxy.Repository{Database: subscriptionReads}}),
		Formats:        subscriptionFormats,
		Settings:       systemRepository,
		Traffic:        s.accessRepository,
		Rules:          &rules.Store{Database: subscriptionReads},
	}
	s.importStore = &importer.Store{Database: database, Reader: s.readPool, Vault: configurationVault, SelfBuiltNames: published.EndpointNameStore{Vault: configurationVault, CanvasEntries: &proxy.Repository{Database: subscriptionReads}}}
	s.importStore.DeletionReferences = importDeletionReferences{}
	subscriptionService.Sources.Register(s.importStore.CachedSource())
	subscriptionService.Sources.Register(s.importStore.RelaySource())
	subscriptionService.ClientChains = s.importStore
	subscriptionService.ImportNames = s.importStore
	(&importer.Handler{Store: s.importStore, Auth: authHandler, Audit: systemRepository}).Register(mux)
	portalRepository := &portal.Repository{Database: database}
	(&portal.Handler{Repository: portalRepository, Auth: authHandler, Audit: systemRepository,
		Service: &portal.Service{Repository: portalRepository, Auth: authService, Users: users, Nodes: displayNodes, Traffic: s.accessRepository, Subscriptions: subscriptionService, Devices: devices},
	}).Register(mux)
	// The client rule template is written through the writer connection and
	// checked against the node and policy modules, which own what it refers to.
	ruleStore := &rules.Store{Database: database, Lookup: ruleLookup{nodes: nodeRepository, policies: policyService.Repository}}
	subscriptionService.ServiceSetEnabled = func(ctx context.Context, id string) bool {
		return ruleStore.Lookup.ValidateServiceSet(ctx, id, true) == nil
	}
	subscriptionService.ServiceSetSources = func(ctx context.Context, id string) []format.ExternalProvider {
		svc, err := policyService.Repository.Service(ctx, id)
		if err != nil {
			return nil
		}
		providers := make([]format.ExternalProvider, 0, len(svc.Sources))
		for _, src := range svc.Sources {
			if !src.ClientUsable {
				// Node-native sources (v1.5.4) are for node cores only.
				continue
			}
			providers = append(providers, format.ExternalProvider{
				URL:             src.URL,
				Format:          src.Format,
				Behavior:        src.Behavior,
				IntervalSeconds: src.IntervalSeconds,
			})
		}
		return providers
	}
	if err := ruleStore.Initialize(context.Background()); err != nil {
		return nil, err
	}
	proxyHandler.RelayProxies = subscriptionService
	(&subscription.Handler{Service: subscriptionService, Auth: authHandler, Audit: systemRepository, Rules: ruleStore, Profiles: ruleStore, ServiceRules: serviceRules{policies: policyService.Repository}, PanelAddress: func(ctx context.Context) (string, int) {
		endpoint, err := systemRepository.ReadInstallEndpoint(ctx)
		if err != nil {
			return "", 0
		}
		return endpoint.Host, endpoint.HTTPPort
	}}).Register(mux)
	displayCertificates := certificate.NewService(&certificate.Repository{Database: s.readPool, Vault: configurationVault})
	displayProxyRepository := &proxy.Repository{Database: s.readPool, Vault: configurationVault, Certificates: displayCertificates}
	displayPolicy := &policy.Service{
		Repository:       &policy.Repository{Database: s.readPool, Vault: configurationVault},
		Nodes:            displayNodes,
		Proxies:          displayProxyRepository,
		NodeCapabilities: nodePolicyCapabilities(displayNodes),
	}
	displayProxy := &proxy.Service{Repository: displayProxyRepository, Nodes: displayNodes, Policies: displayPolicy, Networks: displayPolicy}
	deploymentHandler := &deployment.Handler{Repository: deployments, Nodes: nodeRepository, Auth: authHandler, Audit: systemRepository, Users: users, Proxy: proxyService, Networks: policyService}
	deploymentHandler.Register(mux, &deployment.Handler{Repository: displayDeployments, Nodes: displayNodes, Users: displayUsers, Proxy: displayProxy, Networks: displayPolicy, Auth: authHandler})
	s.operationRunner = &deployment.OperationRunner{Repository: deployments, Deployments: deploymentHandler, CoreAudit: systemRepository, Catalogue: systemRepository, Tunnels: proxyService, Users: users, Logger: logger}
	(&deployment.OperationHandler{Deployments: deploymentHandler, Runner: s.operationRunner, Tunnels: proxyService}).Register(mux)
	notificationRepo := &notification.Repository{Database: database, Vault: configurationVault}
	s.notificationWorker = &notification.Worker{
		Repository: notificationRepo,
		Sources:    &nodeNotificationSources{nodes: displayNodes},
		Sender:     notification.Sender{},
		Publish:    eventBus.Publish,
		Logger:     logger,
		Interval:   60 * time.Second,
	}
	(&notification.Handler{
		Repository: notificationRepo,
		Worker:     s.notificationWorker,
		Auth:       authHandler,
		Audit:      systemRepository,
		RulesChanged: func(ctx context.Context) error {
			// Publish revised display thresholds before readers reload inventory,
			// so a retained runtime snapshot cannot restore the old threshold.
			if _, err := runtimeSnapshots.List(ctx); err != nil {
				return err
			}
			eventBus.Publish("node_status", map[string]string{"nodeId": ""})
			eventBus.Publish("dashboard_status", map[string]bool{"changed": true})
			return nil
		},
	}).Register(mux)
	mux.Handle("GET /api/v1/events", eventBus.Handler(authHandler))
	mux.Handle("GET /api/v1/operations", authHandler.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, size, err := httpapi.Pagination(r)
		if err != nil {
			httpapi.Error(w, 400, "invalid_request", "Invalid pagination")
			return
		}
		items, total, err := systemRepository.List(r.Context(), r.URL.Query().Get("keyword"), page, size)
		if err != nil {
			logger.Error("operation query failed", "error", err)
			httpapi.Error(w, 500, "internal_error", "Operation query failed")
			return
		}
		httpapi.JSON(w, 200, map[string]any{"items": items, "total": total, "page": page, "pageSize": size})
	}), true))
	mux.HandleFunc("GET /healthz", s.healthHTTP)
	mux.Handle("/api/", authHandler.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpapi.Error(w, 404, "not_found", "API endpoint not found")
	}), true))
	mux.HandleFunc("/sub/", func(w http.ResponseWriter, r *http.Request) {
		httpapi.Error(w, 404, "not_found", "Subscription not found")
	})
	mux.HandleFunc("GET /install/ca.pem", s.installCA)
	mux.Handle("/", staticHandler(files, func(ctx context.Context) string {
		// An unreadable setting falls back to the default, so the Owner is
		// never locked out of the admin login by a damaged row.
		if entry, err := systemRepository.ReadAdminEntry(ctx); err == nil {
			return entry.Path
		}
		return system.DefaultAdminEntry
	}))
	var handler http.Handler = mux
	if value, set := os.LookupEnv("QUI_READ_TIMING"); set {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return nil, fmt.Errorf("QUI_READ_TIMING: %w", err)
		}
		if enabled {
			handler = readtiming.Middleware(handler, logger)
		}
	}
	handler = compressJSON(handler)
	s.HTTP = &http.Server{Addr: c.HTTPAddress, Handler: s.admission.wrap(securityHeaders(handler, !c.Development)), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
	if !c.Development {
		s.HTTP.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS13}
		if existing {
			material, err := c.TLS.ServerConfig()
			if err != nil {
				return nil, err
			}
			s.HTTP.TLSConfig.Certificates = material.Certificates
			s.preparedTLS = true
		}
	}
	return s, nil
}

// prepareSetupToken generates and publishes the one-time first-run token when
// the panel has no Owner yet. The token is logged once and written to
// <data_dir>/setup-token with mode 0600; the auth service removes the file and
// clears the token after a successful setup.
func (s *Server) prepareSetupToken() error {
	initialized, err := s.authService.Repository.Initialized(context.Background())
	if err != nil {
		return err
	}
	if initialized {
		return nil
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	tokenPath := filepath.Join(filepath.Dir(s.Config.Database), "setup-token")
	// os.WriteFile keeps the mode of an already-existing file, so a stale token
	// file with wider permissions would stay wider. Remove it first, then create
	// exclusively with mode 0600.
	if err := os.Remove(tokenPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove stale setup token: %w", err)
	}
	file, err := os.OpenFile(tokenPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("write setup token: %w", err)
	}
	if _, err := file.WriteString(token + "\n"); err != nil {
		file.Close()
		return fmt.Errorf("write setup token: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("write setup token: %w", err)
	}
	s.authService.SetSetupToken(token, tokenPath)
	s.Logger.Warn("first-run setup token", "token", token, "file", tokenPath)
	return nil
}

func (s *Server) healthHTTP(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.Database.PingContext(ctx); err != nil {
		httpapi.Error(w, 503, "not_ready", "Database unavailable")
		return
	}
	httpapi.JSON(w, 200, map[string]string{"status": "ok", "service": "proxy-panel"})
}

// Close releases the server's read pool, including before Serve starts.
// Call it only before Serve or after Serve returns. The caller owns the writer.
func (s *Server) Close() error {
	if s.readPool == nil {
		return nil
	}
	pool := s.readPool
	s.readPool = nil
	return pool.Close()
}

func (s *Server) Serve(ctx context.Context, httpListener, grpcListener net.Listener) (resultErr error) {
	defer func() { resultErr = errors.Join(resultErr, s.Close()) }()
	if s.restoreStartup != nil {
		if err := s.restoreStartup(ctx); err != nil {
			return err
		}
	}
	// Only the newest imported Agent release is kept (v1.6.1).
	if err := s.agentReleases.Prune(ctx); err != nil {
		s.Logger.Warn("agent release prune failed", "error", err)
	}
	if err := s.tunnelPublications.ReconcileTunnelPublications(ctx, true); err != nil {
		s.Logger.Error("startup tunnel publication finalization failed", "error", err)
	}
	background, stopBackground := context.WithCancel(ctx)
	var jobs sync.WaitGroup
	jobs.Add(18)
	defer func() { stopBackground(); jobs.Wait() }()
	go func() { defer jobs.Done(); s.nodeRepository.Liveness.Run(background, s.Logger) }()
	go func() { defer jobs.Done(); s.runtimeSnapshots.Run(background, s.Logger) }()
	go func() { defer jobs.Done(); s.statistics.Run(background) }()
	go func() { defer jobs.Done(); s.runRelayCleanup(background) }()
	go func() { defer jobs.Done(); s.runSpaceMaintenance(background) }()
	go func() { defer jobs.Done(); s.runTunnelFinalization(background) }()
	go func() { defer jobs.Done(); s.operationRunner.Run(background) }()
	go func() { defer jobs.Done(); s.cycleScheduler.run(background) }()
	// One worker owns issuance and renewal: it marks interrupted runs, sweeps
	// hourly and issues one certificate at a time.
	go func() { defer jobs.Done(); s.certificates.Run(background) }()
	go func() { defer jobs.Done(); s.certificateDeployer.run(background) }()
	go func() { defer jobs.Done(); s.latencyScheduler.Run(background) }()
	go func() { defer jobs.Done(); s.importStore.Run(background) }()
	go func() { defer jobs.Done(); s.sourceRefresher.Run(background) }()
	go func() {
		defer jobs.Done()
		s.runNotifications(background)
	}()
	go func() {
		defer jobs.Done()
		s.quotaDeployer.run(background)
	}()
	go func() {
		defer jobs.Done()
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			operation, cancel := context.WithTimeout(background, 5*time.Minute)
			err := s.backupService.RunDue(operation, time.Now().UTC())
			cancel()
			if err != nil && !errors.Is(err, system.ErrBackupBusy) && background.Err() == nil {
				s.Logger.Error("automatic backup operation failed")
			}
			select {
			case <-background.Done():
				return
			case <-ticker.C:
			case <-s.backupWake:
			}
		}
	}()
	go func() {
		defer jobs.Done()
		for {
			cleanup, cancel := context.WithTimeout(background, 10*time.Second)
			upgrading, err := s.agentUpgradeRunning(cleanup)
			var pending bool
			if err == nil && !upgrading {
				pending, err = s.accessRepository.AdvanceRetention(cleanup, time.Now().UTC())
			}
			if err == nil && !upgrading {
				var more bool
				more, err = s.accessRepository.AdvanceTrafficStorage(cleanup, time.Now().UTC())
				pending = pending || more
			}
			if err == nil && !upgrading {
				var more bool
				more, err = access.PrepareNodeTrafficHours(cleanup, s.Database, 16)
				pending = pending || more
			}
			cancel()
			if err != nil && background.Err() == nil {
				s.Logger.Error("access and traffic storage cleanup failed", "error", err)
			}
			delay := time.Hour
			if pending {
				delay = time.Second
			}
			if err != nil || upgrading {
				delay = time.Minute
			}
			timer := time.NewTimer(delay)
			select {
			case <-background.Done():
				timer.Stop()
				return
			case <-timer.C:
			case <-s.retentionWake:
				timer.Stop()
			}
		}
	}()
	go func() {
		defer jobs.Done()
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			work, cancel := context.WithTimeout(background, 10*time.Second)
			err := s.trafficService.ResumePendingTraffic(work, time.Now().UTC())
			cancel()
			if err != nil && background.Err() == nil {
				s.Logger.Warn("traffic accounting continuation pending")
			}
			select {
			case <-background.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	s.HTTP.BaseContext = func(net.Listener) context.Context { return ctx }
	defer httpListener.Close()
	defer grpcListener.Close()
	errs := make(chan error, 2)
	s.health.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	go func() {
		var err error
		if s.Config.Development {
			err = s.HTTP.Serve(httpListener)
		} else {
			if s.preparedTLS {
				err = s.HTTP.ServeTLS(httpListener, "", "")
			} else {
				err = s.HTTP.ServeTLS(httpListener, s.Config.TLS.Certificate, s.Config.TLS.Key)
			}
		}
		if !errors.Is(err, http.ErrServerClosed) {
			errs <- err
		}
	}()
	go func() {
		if err := s.GRPC.Serve(grpcListener); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			errs <- err
		}
	}()
	s.Logger.Info("panel started", "http", httpListener.Addr().String(), "grpc", grpcListener.Addr().String(), "development", s.Config.Development)
	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-errs:
	}
	s.health.Shutdown()
	s.admission.stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), s.Config.ShutdownTimeout)
	defer cancel()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := s.HTTP.Shutdown(shutdownCtx); err != nil {
			s.HTTP.Close()
		}
	}()
	go func() {
		defer wg.Done()
		finished := make(chan struct{})
		go func() { s.GRPC.GracefulStop(); close(finished) }()
		select {
		case <-finished:
		case <-shutdownCtx.Done():
			s.GRPC.Stop()
			<-finished
		}
	}()
	wg.Wait()
	s.admission.wait()
	s.Logger.Info("panel stopped")
	return runErr
}

// ConfigureRestore is called only before serving; runtime replacement gets a
// fresh handler graph. No remote executable or arbitrary target is accepted.
func (s *Server) ConfigureRestore(hooks *system.OnlineRestore) { s.systemHandler.Restore = hooks }

// adminEntryMarker tells the frontend that this page load is the admin login
// path. A meta tag rather than inline script: the CSP is script-src 'self'.
const adminEntryMarker = `<meta name="qui-entry" content="admin">`

// staticHandler serves the embedded frontend. Unknown page paths get
// index.html for the router; only the current admin login path (adminEntry)
// gets the admin marker, so the address is not disclosed on any other path.
func staticHandler(files fs.FS, adminEntry func(context.Context) string) http.Handler {
	fileServer := http.FileServer(http.FS(files))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			httpapi.Error(w, 405, "method_not_allowed", "Method not allowed")
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if strings.HasPrefix(name, ".") {
			http.NotFound(w, r)
			return
		}
		stat, err := fs.Stat(files, name)
		if err == nil && !stat.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				if serveCompressedAsset(files, fileServer, w, r, name) {
					return
				}
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		if strings.Contains(path.Base(name), ".") || strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r)
			return
		}
		index, err := fs.ReadFile(files, "index.html")
		if err != nil {
			httpapi.Error(w, 503, "ui_unavailable", "Build the frontend before building the panel binary")
			return
		}
		if adminEntry != nil && path.Clean(r.URL.Path) == adminEntry(r.Context()) {
			index = bytes.Replace(index, []byte("<head>"), []byte("<head>"+adminEntryMarker), 1)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		if r.Method == http.MethodGet {
			w.Write(index)
		}
	})
}

func securityHeaders(next http.Handler, https bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' https://fonts.gstatic.com; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'")
		if https {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) runNotifications(ctx context.Context) {
	if s.notificationWorker == nil || s.eventBus == nil {
		return
	}
	evCh, cancelSub := s.eventBus.Subscribe(32)
	defer cancelSub()

	go s.notificationWorker.Run(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-evCh:
			if !ok {
				return
			}
			if ev.Type == "system.alert" {
				s.notificationWorker.Alert(ctx, ev.Data)
			}
		}
	}
}

type nodeNotificationSources struct {
	nodes *node.Repository
}

func (s *nodeNotificationSources) Nodes(ctx context.Context) ([]notification.NodeSnapshot, error) {
	nodes, _, err := s.nodes.List(ctx, "", 1, 10000, false)
	if err != nil {
		return nil, err
	}
	res := make([]notification.NodeSnapshot, 0, len(nodes))
	facts := s.nodes.Liveness.Snapshot(time.Now())
	for _, n := range nodes {
		if !n.Enabled {
			n.Status = "disabled"
		}
		lastHeartbeat, _ := time.Parse(time.RFC3339Nano, n.LastHeartbeat)
		if lastHeartbeat.IsZero() {
			lastHeartbeat, _ = time.Parse(time.RFC3339, n.LastHeartbeat)
		}
		var addrs []string
		for _, a := range n.PublicAddresses {
			addrs = append(addrs, a.Address)
		}
		res = append(res, notification.NodeSnapshot{
			ID:               n.ID,
			Name:             n.Name,
			Status:           n.Status,
			Liveness:         facts[n.ID],
			LastHeartbeat:    lastHeartbeat,
			LastHeartbeatRaw: n.LastHeartbeat,
			Maintenance:      n.Maintenance,
			Addresses:        addrs,
		})
	}
	return res, nil
}

func (s *nodeNotificationSources) Metrics(ctx context.Context, since time.Time) (map[string]notification.MetricWindow, error) {
	metricsMap, err := s.nodes.RecentMetrics(ctx, since)
	if err != nil {
		return nil, err
	}
	res := make(map[string]notification.MetricWindow, len(metricsMap))
	start := since.Truncate(time.Minute)
	end := time.Now().Truncate(time.Minute)
	minutes := int(end.Sub(start) / time.Minute)
	if minutes <= 0 {
		return res, nil
	}
	for nodeID, samples := range metricsMap {
		// One slot per completed minute; missing minutes remain nil.
		win := notification.MetricWindow{NodeID: nodeID, CPU: make([]*float64, minutes), Memory: make([]*float64, minutes), Disk: make([]*float64, minutes)}
		for _, sm := range samples {
			at, err := time.Parse(time.RFC3339Nano, sm.At)
			if err != nil || at.Before(start) || !at.Before(end) {
				continue
			}
			i := int(at.Sub(start) / time.Minute)
			win.CPU[i], win.Memory[i], win.Disk[i] = sm.CPUPercent, sm.MemoryPercent, sm.DiskPercent
		}
		res[nodeID] = win
	}
	return res, nil
}

func (s *nodeNotificationSources) Traffic(ctx context.Context, now time.Time) (map[string]notification.TrafficSnapshot, error) {
	summaries, err := s.nodes.MachineTrafficSummaries(ctx, now)
	if err != nil {
		return nil, err
	}
	res := make(map[string]notification.TrafficSnapshot, len(summaries))
	for _, sm := range summaries {
		var used *uint64
		if sm.UsedBytes != nil {
			if u, err := strconv.ParseUint(*sm.UsedBytes, 10, 64); err == nil {
				used = &u
			}
		}
		var allowance *uint64
		if sm.Settings.AllowanceBytes != nil && *sm.Settings.AllowanceBytes > 0 {
			a := uint64(*sm.Settings.AllowanceBytes)
			allowance = &a
		}
		res[sm.NodeID] = notification.TrafficSnapshot{
			NodeID:         sm.NodeID,
			UsedBytes:      used,
			AllowanceBytes: allowance,
		}
	}
	return res, nil
}

type serverAdviceSources struct {
	db *sql.DB
}

func (s *serverAdviceSources) HasQUICInbound(ctx context.Context, nodeID string) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM inbounds WHERE node_id=? AND enabled=1 AND protocol IN ('hysteria2','tuic')", nodeID).Scan(&count)
	return count > 0, err
}

func (s *serverAdviceSources) RelayRole(ctx context.Context, nodeID string) (bool, error) {
	var count int
	query := `SELECT (SELECT count(*) FROM tunnel_hops WHERE node_id=? AND role IN ('mid','exit')) +
	(SELECT count(*) FROM inbounds WHERE node_id=? AND (internal_relay=1 OR id IN (SELECT object_id FROM canvas_tunnel_objects WHERE object_kind='inbound')))`
	err := s.db.QueryRowContext(ctx, query, nodeID, nodeID).Scan(&count)
	return count > 0, err
}

func (s *serverAdviceSources) MedianRTT(ctx context.Context, nodeID string) (*float64, error) {
	since := time.Now().Add(-24 * time.Hour).UTC().Format("2006-01-02T15:04:05.000000000Z")
	rows, err := s.db.QueryContext(ctx, "SELECT median_ms FROM node_latency_samples WHERE node_id=? AND at>=? AND median_ms IS NOT NULL ORDER BY median_ms", nodeID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var medians []float64
	for rows.Next() {
		var m float64
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		medians = append(medians, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(medians) == 0 {
		return nil, nil
	}
	n := len(medians)
	var median float64
	if n%2 == 1 {
		median = medians[n/2]
	} else {
		median = (medians[n/2-1] + medians[n/2]) / 2.0
	}
	return &median, nil
}
