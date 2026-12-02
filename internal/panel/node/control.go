package node

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
	"proxycontrol/internal/panel/connections"
	"proxycontrol/internal/platform/agentidentity"
	"proxycontrol/internal/platform/pki"
	accesscontract "proxycontrol/pkg/contracts/access"
	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
	"proxycontrol/pkg/contracts/release"
	"proxycontrol/pkg/contracts/traffic"
)

// HeartbeatInterval is how often the Agent is asked to report. Live connection
// snapshots age with it: the panel keeps a snapshot only for a few intervals,
// so a node that stops reporting leaves no stale count behind.
const HeartbeatInterval = 15 * time.Second

type Control struct {
	pb.UnimplementedAgentControlServer
	Liveness    *Liveness
	Repository  *Repository
	CoreUpdates interface {
		PendingCoreUpdate(context.Context, string) (*pb.CoreUpdateCommand, error)
		CoreUpdateResult(context.Context, string, *pb.CoreUpdateResult) error
		CloseStaleCoreUpdates(context.Context, string) error
	}
	AgentSystemUpdates interface {
		PendingAgentSystemUpdate(context.Context, string) (*pb.AgentSystemUpdateCommand, error)
		AgentSystemUpdateEvent(context.Context, string, *pb.AgentSystemUpdateEvent) ([]byte, error)
	}
	AgentUpdates interface {
		PendingAgentUpdate(context.Context, string) (*pb.AgentUpdateCommand, error)
		AgentUpdateResult(context.Context, string, *pb.AgentUpdateResult) error
		AgentUpdateReserved(context.Context, string) (bool, error)
	}
	Authority        *pki.Authority
	Audit            auditLog
	mu               sync.Mutex
	connected        map[string]*liveStream
	rejections       rejectionLog
	RecoveryRedeploy func(context.Context, string) error
	CataloguePort    func(context.Context) uint32
	Notify           func(string)
	// HeartbeatNotify keeps the legacy event for consumers of heartbeat and
	// disconnect notifications without invalidating the server inventory.
	HeartbeatNotify func(string)
	Runtime         *RuntimeSnapshots
	DashboardNotify func()
	// GuardTargetAlert sends one alert message for a node whose Reality handshake
	// target keeps failing through the Nginx guard. Optional and nil-safe.
	GuardTargetAlert func(nodeID, message string)
	// GuardTargetRecovered sends the recovery notice of a route whose failure was
	// alerted. Optional: without it recovery notices are not sent.
	GuardTargetRecovered func(nodeID, message string)
	// GuardTargetDescribe names the server and inbounds of a failing guard route
	// for the alert text. Optional: without it the alert names only the route.
	GuardTargetDescribe GuardTargetDescriber
	guardAlerts         GuardTargetAlerts

	// Logger receives one warning per refused node certificate, so an operator
	// can see an old Agent still presenting a replaced certificate. Optional;
	// when nil nothing is logged.
	Logger *slog.Logger

	// Connections holds the live per-node connection snapshots. Optional; when
	// nil connection status messages are accepted and ignored.
	Connections *connections.Store
	DeviceGates func(context.Context, string) (*pb.DeviceGateCommand, error)
	GateChanges func() (<-chan struct{}, func())
	// ConnectionsRecorded is called after a fresh snapshot is stored, so the
	// per-user observer can re-evaluate its limit. Optional and nil-safe.
	ConnectionsRecorded func(context.Context, string)
	DeploymentNotify    func(int64)
	Deployment          interface {
		State(context.Context, int64) (desiredstate.State, error)
		Pending(context.Context, string) (*pb.ApplyCommand, error)
		Result(context.Context, string, *pb.ApplyResult) error
		PendingRollback(context.Context, string) (*pb.RollbackCommand, error)
	}
	HealthRecorder interface {
		RecordHealth(context.Context, string, *pb.OutboundHealthBatch) error
	}
	AccessRecorder interface {
		RecordAccess(context.Context, string, *pb.AccessBatch, bool) (string, error)
		RecordTraffic(context.Context, string, *pb.TrafficBatch, bool) (string, error)
	}
}

type liveStream struct {
	cancel      context.CancelFunc
	fingerprint string
}

func (c *Control) Disconnect(nodeID string) {
	c.Liveness.Invalidate(nodeID)
	c.mu.Lock()
	s := c.connected[nodeID]
	c.mu.Unlock()
	if s != nil {
		s.cancel()
	}
}

func certificate(ctx context.Context) (credentials.TLSInfo, error) {
	client, ok := peer.FromContext(ctx)
	if !ok {
		return credentials.TLSInfo{}, ErrIdentity
	}
	info, ok := client.AuthInfo.(credentials.TLSInfo)
	if !ok || len(info.State.PeerCertificates) == 0 || len(info.State.VerifiedChains) == 0 {
		return info, ErrIdentity
	}
	return info, nil
}
func RequireCertificate(ctx context.Context) error {
	_, err := certificate(ctx)
	if err != nil {
		return status.Error(codes.Unauthenticated, "client certificate required")
	}
	return nil
}
func UnaryAuthentication(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	if info.FullMethod != pb.AgentControl_Enroll_FullMethodName {
		if err := RequireCertificate(ctx); err != nil {
			return nil, err
		}
	}
	return handler(ctx, request)
}
func StreamAuthentication(service any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	if err := RequireCertificate(stream.Context()); err != nil {
		return err
	}
	return handler(service, stream)
}
func EnrollmentTLS(base *tls.Config, ca []byte) *tls.Config {
	result := base.Clone()
	// Node authentication has its own CA lifecycle. Do not retain roots from
	// the server TLS configuration after the panel identity module retires them.
	result.ClientCAs = x509.NewCertPool()
	result.ClientCAs.AppendCertsFromPEM(ca)
	result.ClientAuth = tls.VerifyClientCertIfGiven
	return result
}

func (c *Control) Enroll(ctx context.Context, request *pb.EnrollRequest) (*pb.EnrollResponse, error) {
	if request == nil || len(request.EnrollmentToken) == 0 || len(request.EnrollmentToken) > 128 || len(request.Hostname) > 128 || len(request.OperatingSystem) > 256 || len(request.AgentVersion) > 64 {
		return nil, status.Error(codes.InvalidArgument, "invalid enrollment metadata")
	}
	if !release.SupportedAgentVersion(request.AgentVersion) {
		return nil, status.Error(codes.FailedPrecondition, "Agent 1.7.5 or newer is required; upgrade the Agent from its terminal first")
	}
	client, ok := peer.FromContext(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "TLS required")
	}
	if _, ok := client.AuthInfo.(credentials.TLSInfo); !ok {
		return nil, status.Error(codes.Unauthenticated, "TLS required")
	}
	csr, err := pki.ParseCSR(request.CsrPem)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid signed ECDSA P-256 CSR")
	}
	if original, found, err := c.Repository.ReplayEnrollment(ctx, request, csr, c.Authority); found || err != nil {
		if err != nil {
			return nil, status.Error(codes.Unauthenticated, "original enrollment cannot be resumed")
		}
		return original, nil
	}
	id, purpose, err := c.Repository.EnrollmentNodePurpose(ctx, Hash(request.EnrollmentToken))
	if errors.Is(err, ErrToken) {
		return nil, status.Error(codes.Unauthenticated, ErrToken.Error())
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "enrollment unavailable")
	}
	encoded, cert, err := c.Authority.IssueNode(csr, id)
	if err != nil {
		return nil, status.Error(codes.Internal, "certificate issuance failed")
	}
	if err := c.Repository.ConsumeEnrollmentOriginal(ctx, Hash(request.EnrollmentToken), id, purpose, request, csr, encoded, c.Authority.PEM, cert); err != nil {
		if errors.Is(err, ErrToken) {
			// A concurrent identical request may have committed the original.
			if original, found, replayErr := c.Repository.ReplayEnrollment(ctx, request, csr, c.Authority); found && replayErr == nil {
				return original, nil
			}
			return nil, status.Error(codes.Unauthenticated, ErrToken.Error())
		}
		return nil, status.Error(codes.Internal, "enrollment failed")
	}
	c.Runtime.afterCommit(id)
	if purpose == "recover" {
		c.Liveness.Invalidate(id)
		c.mu.Lock()
		live := c.connected[id]
		c.mu.Unlock()
		if live != nil && live.fingerprint != pki.Fingerprint(cert) {
			live.cancel()
		}
	}
	return &pb.EnrollResponse{NodeId: id, CertificatePem: encoded, CaPem: c.Authority.PEM, ExpiresAt: timestamppb.New(cert.NotAfter)}, nil
}

func (c *Control) Connect(stream grpc.BidiStreamingServer[pb.AgentMessage, pb.ServerMessage]) (result error) {
	ctx, cancelCause := context.WithCancelCause(stream.Context())
	cancel := func() { cancelCause(context.Canceled) }
	defer cancel()
	info, err := certificate(ctx)
	if err != nil {
		return status.Error(codes.Unauthenticated, "node certificate required")
	}
	cert := info.State.PeerCertificates[0]
	id, err := pki.NodeID(cert)
	if err != nil {
		return status.Error(codes.Unauthenticated, "invalid node certificate")
	}
	fingerprint := pki.Fingerprint(cert)
	ctx = agentidentity.WithIdentity(ctx, id, fingerprint)
	if err := c.Repository.ValidateIdentity(ctx, id, fingerprint); err != nil {
		if c.Logger != nil {
			attributes := []any{"node", id, "fingerprint", fingerprint}
			if remote, ok := peer.FromContext(ctx); ok && remote.Addr != nil {
				attributes = append(attributes, "peer", remote.Addr.String())
			}
			c.Logger.Warn("node certificate refused", append(attributes, "error", err)...)
		}
		return status.Error(codes.Unauthenticated, "node certificate revoked or unknown")
	}
	var processingSequence uint64
	failure := func(code codes.Code, message string, cause error) error {
		if c.Logger != nil {
			c.Logger.ErrorContext(ctx, "node message operation failed", "node", id, "sequence", processingSequence, "stage", "waiting_db", "error", cause)
		}
		return status.Error(code, message)
	}
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	if first.NodeId != id || first.GetHello() == nil || first.Sequence != 0 || first.MessageId == "" || len(first.MessageId) > 128 || first.Timestamp == nil || first.Timestamp.CheckValid() != nil || len(first.GetHello().AgentVersion) > 64 {
		return status.Error(codes.InvalidArgument, "first message must be Hello for authenticated node")
	}
	if !release.SupportedAgentVersion(first.GetHello().AgentVersion) {
		return status.Error(codes.FailedPrecondition, "Agent 1.7.5 or newer is required; upgrade the Agent from its terminal first")
	}
	c.mu.Lock()
	if c.connected == nil {
		c.connected = map[string]*liveStream{}
	}
	if c.connected[id] != nil {
		c.mu.Unlock()
		return status.Error(codes.AlreadyExists, "node already connected")
	}
	entry := &liveStream{cancel: cancel, fingerprint: fingerprint}
	c.connected[id] = entry
	c.mu.Unlock()
	defer func() {
		if result != nil && c.Logger != nil {
			c.Logger.Error("node stream failed", "node", id, "error", result)
		}
	}()
	defer func() {
		c.mu.Lock()
		if current := c.connected[id]; current == entry {
			delete(c.connected, id)
		}
		c.mu.Unlock()
	}()

	draining := len(metadata.ValueFromIncomingContext(ctx, pb.ReplacementDrain)) != 0
	var session liveSession
	var helloReceipt uint64
	if !draining {
		session = c.Liveness.Connect(id, fingerprint, time.Now())
		helloReceipt = c.Liveness.Receive(session, time.Now())
	}
	defer func() { c.Liveness.Disconnect(session, time.Now()) }()
	go func() { <-ctx.Done(); c.Liveness.Disconnect(session, time.Now()) }()
	type gatePacket struct {
		message *pb.AgentMessage
		err     error
		receipt uint64
	}
	incoming := make(chan gatePacket, 1)
	go func() {
		for {
			message, err := stream.Recv()
			if err == nil {
				if validation := validateMessage(id, message); validation != nil {
					err = status.Error(codes.InvalidArgument, validation.Error())
				}
			}
			var receipt uint64
			if err == nil && !draining {
				receipt = c.Liveness.Receive(session, time.Now())
			}
			if err != nil && !draining {
				c.Liveness.Disconnect(session, time.Now())
				// EOF may be a half-close after final valid messages. Revoke
				// display evidence immediately and finish their durable receipts.
				if !errors.Is(err, io.EOF) {
					cancelCause(err)
				}
			}
			select {
			case incoming <- gatePacket{message, err, receipt}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	// A recovery may have committed while this peer waited to send Hello.
	if err := c.Repository.ValidateIdentity(ctx, id, fingerprint); err != nil {
		return failure(codes.Unauthenticated, "node certificate revoked or unknown", err)
	}
	drainValues := metadata.ValueFromIncomingContext(ctx, pb.ReplacementDrain)
	validateDrain := func() error {
		if len(drainValues) != 1 || len(drainValues[0]) != 64 {
			return status.Error(codes.InvalidArgument, "invalid recovery token digest")
		}
		if err := c.Repository.checkReplacementDrain(ctx, id, fingerprint, drainValues[0]); err != nil {
			return status.Error(codes.FailedPrecondition, err.Error())
		}
		return nil
	}
	if draining {
		if err := validateDrain(); err != nil {
			return err
		}
		if err := stream.SendHeader(metadata.Pairs(pb.ReplacementDrain, "ready")); err != nil {
			return err
		}
	}
	if !draining {
		if c.Connections != nil {
			c.Connections.SetGateSupport(id, first.GetHello().DeviceGateSupported && c.DeviceGates != nil)
		}
		defer func() {
			c.Liveness.Disconnect(session, time.Now())
			cancel()
			if c.Connections != nil {
				c.Connections.SetGateSupport(id, false)
			}
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := c.Repository.Offline(cleanup, id); err == nil {
				c.Runtime.afterCommit(id)
			} else if c.Logger != nil {
				c.Logger.Error("persist offline node status", "node", id, "error", err)
			}
			if err := c.Repository.unconfirmTuning(cleanup, id); err != nil && c.Logger != nil {
				c.Logger.Error("persist disconnected tuning state", "node", id, "error", err)
			}
			c.notifyHeartbeat(id)
		}()
		if err := c.Repository.unconfirmTuning(ctx, id); err != nil {
			return failure(codes.Internal, "tuning recovery failed", err)
		}
	}
	sentTuningID := ""
	last, err := c.Repository.HandshakeSequence(ctx, id, first.GetHello().LastAckedSequence)
	if err != nil {
		return failure(codes.FailedPrecondition, "original node sequence or accepted message unavailable", err)
	}
	if first.GetHello().LastAckedSequence > last {
		return status.Error(codes.FailedPrecondition, "central sequence older than node state")
	}
	restartSupported := first.GetHello().CoreRestartSupported
	healthCheckSupported := first.GetHello().HealthCheckSupported
	if !draining {
		if err := c.Repository.AgentVersion(ctx, id, first.GetHello().AgentVersion); err != nil {
			return failure(codes.Internal, "node version persistence failed", err)
		}
		c.Runtime.afterCommit(id)
		if _, err := c.Repository.Database.ExecContext(ctx, "UPDATE nodes SET core_restart_supported=? WHERE id=?", restartSupported, id); err != nil {
			return failure(codes.Internal, "restart capability persistence failed", err)
		}
		if err := c.Repository.healthCapability(ctx, id, healthCheckSupported); err != nil {
			return failure(codes.Internal, "health capability persistence failed", err)
		}
	}
	retirementRecorder, retirementOK := c.AccessRecorder.(interface {
		NegotiateTrafficDelivery(context.Context, string, string, string, uint64, uint64) error
		ConfirmTrafficDelivery(context.Context, string, string, uint64) error
		RequireTrafficProtocol(context.Context, string, bool) error
	})
	trafficRetirementSupported := retirementOK && first.GetHello().TrafficRetirementSupported
	if retirementOK {
		if err := retirementRecorder.RequireTrafficProtocol(ctx, id, trafficRetirementSupported); err != nil {
			return status.Error(codes.FailedPrecondition, err.Error())
		}
		if trafficRetirementSupported {
			hello := first.GetHello()
			if err := retirementRecorder.NegotiateTrafficDelivery(ctx, id, hello.TrafficQueueId, fingerprint, hello.TrafficConfirmedSeq, hello.TrafficIssuedSeq); err != nil {
				return status.Error(codes.FailedPrecondition, err.Error())
			}
		}
	}
	multiSupported := first.GetHello().MultiCoreSupported
	nodeTrafficSupported := first.GetHello().NodeTrafficSupported && c.AccessRecorder != nil
	// The GOST flag is the Agent's own statement that it can install and remove
	// the GOST component, even while GOST is absent, so it is what gates a GOST
	// install task; it is never inferred from the Agent version text.
	updateSupported := first.GetHello().CoreUpdateSupported && c.CoreUpdates != nil
	systemSupported := first.GetHello().AgentSystemUpdateSupported && c.AgentSystemUpdates != nil
	agentUpdateSupported := first.GetHello().AgentUpdateSupported && c.AgentUpdates != nil
	agentRecoverySupported := agentUpdateSupported && first.GetHello().AgentRecoverySupported
	if !draining {
		gostSupported := first.GetHello().GostCoreSupported
		nginxSupported := first.GetHello().NginxCoreSupported
		if _, err := c.Repository.Database.ExecContext(ctx, "UPDATE nodes SET multi_core_supported=?,node_traffic_supported=?,gost_core_supported=?,nginx_core_supported=? WHERE id=?", multiSupported, nodeTrafficSupported, gostSupported, nginxSupported, id); err != nil {
			return failure(codes.Internal, "multi-core negotiation persistence failed", err)
		}
		if err := c.Repository.AgentSystemUpdateSupport(ctx, id, systemSupported, first.GetHello().AgentSystemUpdateError, first.GetHello().AgentBootstrapVersion); err != nil {
			return status.Error(codes.Internal, err.Error())
		}
		if err := c.Repository.AgentUpdateSupport(ctx, id, agentUpdateSupported, agentRecoverySupported); err != nil {
			return failure(codes.Internal, "Agent update capability persistence failed", err)
		}
		if err := c.Repository.CoreUpdateSupport(ctx, id, updateSupported); err != nil {
			return failure(codes.Internal, "core update capability persistence failed", err)
		}
		// Closing a stale update waits until this connection stored fresh
		// capabilities; see coreUpdateCapabilitiesStored.
	}
	coreUpdates := &coreUpdateSession{}
	settingsSession := &settingsContractSession{}
	if !draining {
		if _, err := c.Repository.Database.ExecContext(ctx, "UPDATE nodes SET tcp_probe_supported=? WHERE id=?", first.GetHello().TcpProbeSupported, id); err != nil {
			return failure(codes.Internal, "probe capability persistence failed", err)
		}
	}
	serverSequence := uint64(0)
	send := func(payload any) error {
		serverSequence++
		messageID, err := RandomID()
		if err != nil {
			return err
		}
		message := &pb.ServerMessage{NodeId: id, MessageId: messageID, Sequence: serverSequence, Timestamp: timestamppb.Now()}
		switch p := payload.(type) {
		case *pb.TuningCommand:
			message.Payload = &pb.ServerMessage_TuningCommand{TuningCommand: p}
		case *pb.TCPProbeCommand:
			message.Payload = &pb.ServerMessage_TcpProbeCommand{TcpProbeCommand: p}
		case *pb.DeviceGateCommand:
			message.Payload = &pb.ServerMessage_DeviceGateCommand{DeviceGateCommand: p}
		case *pb.Welcome:
			message.Payload = &pb.ServerMessage_Welcome{Welcome: p}
		case *pb.Ack:
			message.Payload = &pb.ServerMessage_Ack{Ack: p}
		case *pb.HealthCheckCommand:
			message.Payload = &pb.ServerMessage_HealthCheckCommand{HealthCheckCommand: p}
		case *pb.ApplyCommand:
			message.Payload = &pb.ServerMessage_ApplyCommand{ApplyCommand: p}
		case *pb.RollbackCommand:
			message.Payload = &pb.ServerMessage_RollbackCommand{RollbackCommand: p}
		case *pb.RemoveCoreCommand:
			message.Payload = &pb.ServerMessage_RemoveCoreCommand{RemoveCoreCommand: p}
		case *pb.CoreUpdateCommand:
			message.Payload = &pb.ServerMessage_CoreUpdateCommand{CoreUpdateCommand: p}
		case *pb.AgentUpdateCommand:
			message.Payload = &pb.ServerMessage_AgentUpdateCommand{AgentUpdateCommand: p}
		case *pb.AgentSystemUpdateCommand:
			message.Payload = &pb.ServerMessage_AgentSystemUpdateCommand{AgentSystemUpdateCommand: p}
		}
		return stream.Send(message)
	}
	c.Liveness.SendingAck(session, helloReceipt)
	cataloguePort := uint32(0)
	if c.CataloguePort != nil {
		cataloguePort = c.CataloguePort(ctx)
	}
	if err := send(&pb.Welcome{TrafficRetirementSupported: trafficRetirementSupported, MultiCoreSupported: multiSupported, NodeTrafficSupported: nodeTrafficSupported, LastAcceptedSequence: last, HeartbeatIntervalSeconds: uint32(HeartbeatInterval / time.Second), CoreUpdateSupported: updateSupported, AgentSystemUpdateSupported: systemSupported, AgentUpdateSupported: agentUpdateSupported, AgentRecoverySupported: agentRecoverySupported, HealthCheckSupported: healthCheckSupported, CoreRestartSupported: restartSupported, DeviceGateSupported: first.GetHello().DeviceGateSupported && c.DeviceGates != nil, NodeCaMigrationPlanDigest: "", NodeCaReconfirmationPlanDigest: "", AgentCataloguePort: cataloguePort}); err != nil {
		return err
	}
	if !draining {
		c.Liveness.Establish(session)
		c.Liveness.Complete(session, helloReceipt)
	}
	var changes <-chan struct{}
	if !draining && c.GateChanges != nil {
		var cancel func()
		changes, cancel = c.GateChanges()
		defer cancel()
	}
	refresh := time.NewTicker(deviceGateRefreshInterval)
	defer refresh.Stop()
	var gateDelivery deviceGateDelivery
	sendGates := func() error {
		if draining || !first.GetHello().DeviceGateSupported || c.DeviceGates == nil {
			return nil
		}
		if err := c.Repository.ValidateIdentity(ctx, id, fingerprint); err != nil {
			return failure(codes.Unauthenticated, "node certificate revoked or disabled", err)
		}
		current, e := c.Repository.GetForCoreSelection(ctx, id)
		if e != nil || !AnyGateSupported(current.Capabilities) {
			return nil
		}
		command, e := c.DeviceGates(ctx, id)
		if e != nil || command == nil {
			return nil
		}
		return gateDelivery.send(command, time.Now(), send)
	}
	for {
		var packet gatePacket
		select {
		case <-ctx.Done():
			if errors.Is(context.Cause(ctx), io.EOF) {
				return nil
			}
			return context.Cause(ctx)
		case <-changes:
			if err := sendGates(); err != nil {
				return err
			}
			continue
		case <-refresh.C:
			if err := sendGates(); err != nil {
				return err
			}
			continue
		case packet = <-incoming:
		}
		message, err := packet.message, packet.err
		if message != nil {
			processingSequence = message.Sequence
		}
		if errors.Is(err, io.EOF) {
			if draining {
				if err := validateDrain(); err != nil {
					return err
				}
				stream.SetTrailer(metadata.Pairs(pb.ReplacementDrain, "confirmed"))
			}
			return nil
		}
		if err != nil {
			return err
		}
		if err := c.Repository.ValidateIdentity(ctx, id, fingerprint); err != nil {
			return failure(codes.Unauthenticated, "node certificate revoked or disabled", err)
		}
		if draining && message.GetTrafficConfirmation() == nil && message.GetTrafficBatch() == nil && message.GetAccessBatch() == nil {
			return status.Error(codes.InvalidArgument, "only final telemetry is accepted during replacement")
		}
		if err := validateMessage(id, message); err != nil {
			return status.Error(codes.InvalidArgument, err.Error())
		}
		lastSequence, err := c.Repository.LastSequence(ctx, id)
		if err != nil {
			return failure(codes.Internal, "node sequence unavailable", err)
		}
		if message.Sequence > lastSequence+1 {
			return status.Error(codes.FailedPrecondition, "agent sequence gap")
		}
		if err := c.Repository.CheckAcceptedMessage(ctx, id, message); err != nil {
			return failure(codes.FailedPrecondition, "original accepted message conflicts or is unavailable", err)
		}
		accessBatchID := ""
		trafficBatchID := ""
		if batch := message.GetAccessBatch(); batch != nil {
			if c.AccessRecorder == nil {
				return status.Error(codes.FailedPrecondition, "access recorder unavailable")
			}
			accessBatchID, err = c.AccessRecorder.RecordAccess(ctx, id, batch, message.Sequence > lastSequence)
			if err != nil {
				batchID := ""
				if decoded, decodeErr := accesscontract.DecodeBatch(batch.BatchJson); decodeErr == nil {
					batchID = decoded.ID
				}
				c.logBatchRejection(id, "access", batchID, err)
				return status.Error(codes.FailedPrecondition, "access batch rejected")
			}
		}
		if confirmation := message.GetTrafficConfirmation(); confirmation != nil {
			if confirmation.QueueId != first.GetHello().TrafficQueueId {
				return status.Error(codes.FailedPrecondition, "traffic_delivery_conflict: confirmation differs from negotiated identity")
			}
			if !trafficRetirementSupported {
				return status.Error(codes.FailedPrecondition, "traffic retirement not negotiated")
			}
			if err := retirementRecorder.ConfirmTrafficDelivery(ctx, id, confirmation.QueueId, confirmation.ConfirmedSeq); err != nil {
				return status.Error(codes.FailedPrecondition, err.Error())
			}
		}
		if batch := message.GetTrafficBatch(); batch != nil {
			if trafficRetirementSupported && batch.QueueId != first.GetHello().TrafficQueueId {
				return status.Error(codes.FailedPrecondition, "traffic_delivery_conflict: queue differs from negotiated identity")
			}
			if trafficRetirementSupported && (batch.QueueId == "" || batch.DeliverySeq == 0) {
				return status.Error(codes.FailedPrecondition, "traffic delivery identity missing")
			}
			if !trafficRetirementSupported && (batch.QueueId != "" || batch.DeliverySeq != 0) {
				return status.Error(codes.FailedPrecondition, "traffic retirement not negotiated")
			}
			if c.AccessRecorder == nil {
				return status.Error(codes.FailedPrecondition, "traffic recorder unavailable")
			}
			decoded, decodeErr := traffic.Decode(batch.BatchJson)
			if decodeErr != nil {
				return status.Error(codes.InvalidArgument, "invalid traffic batch")
			}
			for _, counter := range decoded.Counters {
				if counter.Kind == "node" && !nodeTrafficSupported {
					return status.Error(codes.FailedPrecondition, "node traffic not negotiated")
				}
			}
			trafficBatchID, err = c.AccessRecorder.RecordTraffic(ctx, id, batch, message.Sequence > lastSequence)
			if err != nil {
				c.logBatchRejection(id, "traffic", decoded.ID, err)
				var coded interface{ RejectionReason() (string, int64) }
				if errors.As(err, &coded) {
					reason, _ := coded.RejectionReason()
					if reason == "traffic_delivery_retired" || reason == "traffic_delivery_conflict" {
						return status.Error(codes.FailedPrecondition, reason+": retain the original node queue and restore matching state")
					}
				}
				return status.Error(codes.FailedPrecondition, "traffic batch rejected")
			}
		}
		if status := message.GetConnectionStatus(); status != nil && c.Connections != nil && message.Sequence > lastSequence {
			// A live connection snapshot is advisory: keep it if it is valid,
			// ignore it otherwise, but never fail the stream over it. The
			// envelope size is already bounded by validateMessage.
			if multiSupported && len(status.Cores) > 0 {
				if c.recordCoreConnections(id, status) == nil && c.ConnectionsRecorded != nil {
					c.ConnectionsRecorded(ctx, id)
				}
			} else if snapshot, decodeErr := traffic.DecodeConnections(status.SnapshotJson); decodeErr == nil && snapshot.NodeID == id {
				if c.Connections.Record(id, snapshot) == nil && c.ConnectionsRecorded != nil {
					c.ConnectionsRecorded(ctx, id)
				}
			}
		}
		ignoredApply := false
		if result := message.GetApplyResult(); result != nil {
			if c.Deployment == nil {
				return status.Error(codes.FailedPrecondition, "deployment unavailable")
			}
			if err := c.Deployment.Result(ctx, id, result); err != nil {
				var ignored *IgnoredDeploymentResult
				if !errors.As(err, &ignored) {
					return status.Error(codes.FailedPrecondition, "deployment result rejected")
				}
				ignoredApply = true
				if c.Logger != nil {
					c.Logger.Warn("finalized deployment result ignored", "node_id", id, "revision", result.Revision, "reason", ignored.Reason)
				}
			}
		}
		confirmedRevision := int64(0)
		if heartbeat := message.GetHeartbeat(); heartbeat != nil && c.Deployment != nil && message.Sequence > lastSequence {
			confirmedRevision = c.confirmDeploymentByHeartbeat(ctx, id, heartbeat)
		}
		if batch := message.GetOutboundHealth(); batch != nil {
			// Health observations remain independent from executable receipts.
			if c.HealthRecorder == nil {
				return status.Error(codes.FailedPrecondition, "outbound health recorder unavailable")
			}
			if err := c.HealthRecorder.RecordHealth(ctx, id, batch); err != nil {
				return status.Error(codes.InvalidArgument, "invalid outbound health batch")
			}
		}
		if result := message.GetCoreUpdateResult(); result != nil {
			if !updateSupported {
				return status.Error(codes.FailedPrecondition, "core updates unavailable")
			}
			if err := c.CoreUpdates.CoreUpdateResult(ctx, id, result); err != nil {
				return status.Error(codes.FailedPrecondition, "core update result rejected")
			}
		}
		if result := message.GetRemoveCoreResult(); result != nil {
			handler, ok := c.CoreUpdates.(interface {
				RemoveCoreResult(context.Context, string, *pb.RemoveCoreResult) error
			})
			if !multiSupported || !ok {
				return status.Error(codes.FailedPrecondition, "core removal unsupported")
			}
			if err := handler.RemoveCoreResult(ctx, id, result); err != nil {
				return status.Error(codes.FailedPrecondition, "core removal result rejected")
			}
		}
		if result := message.GetAgentUpdateResult(); result != nil {
			if !agentUpdateSupported {
				return status.Error(codes.FailedPrecondition, "Agent updates unavailable")
			}
			if err := c.AgentUpdates.AgentUpdateResult(ctx, id, result); err != nil {
				return status.Error(codes.FailedPrecondition, "Agent update result rejected")
			}
		}
		if result := message.GetTcpProbeResult(); result != nil {
			if !first.GetHello().TcpProbeSupported {
				return status.Error(codes.FailedPrecondition, "TCP probes unsupported")
			}
			if err := c.Repository.recordTCPProbe(ctx, id, result); err != nil {
				return status.Error(codes.FailedPrecondition, "TCP probe result rejected")
			}
		}
		if result := message.GetHealthCheckResult(); result != nil {
			if !healthCheckSupported {
				return status.Error(codes.FailedPrecondition, "health checks unsupported")
			}
			if err := c.Repository.recordHealthCheck(ctx, id, result); err != nil {
				return status.Error(codes.FailedPrecondition, "health observation rejected")
			}
		}
		var systemAck []byte
		if event := message.GetAgentSystemUpdateEvent(); event != nil {
			if c.AgentSystemUpdates == nil {
				return status.Error(codes.FailedPrecondition, "system updates unavailable")
			}
			var err error
			systemAck, err = c.AgentSystemUpdates.AgentSystemUpdateEvent(ctx, id, event)
			if err != nil {
				return status.Error(codes.FailedPrecondition, err.Error())
			}
		}
		var wasEmptyCaps bool
		if message.GetCapabilities() != nil {
			var prev string
			_ = c.Repository.Database.QueryRowContext(ctx, "SELECT capabilities_json FROM nodes WHERE id=?", id).Scan(&prev)
			wasEmptyCaps = (prev == "" || prev == "{}")
		}
		accepted, err := c.Repository.record(ctx, id, fingerprint, message)
		if err != nil && c.Logger != nil {
			c.Logger.ErrorContext(ctx, "persist node message", "node", id, "sequence", message.Sequence, "stage", "waiting_db", "error", err)
		}
		if errors.Is(err, ErrIdentity) {
			return status.Error(codes.Unauthenticated, "node certificate retired during message processing")
		}
		if errors.Is(err, ErrSequence) {
			return status.Error(codes.FailedPrecondition, err.Error())
		}
		if err != nil {
			return status.Error(codes.Internal, "message persistence failed")
		}
		if message.Sequence > lastSequence && (message.GetHeartbeat() != nil || message.GetCapabilities() != nil) {
			c.Runtime.afterCommit(id)
		}
		if (message.GetCapabilities() != nil || len(message.GetAgentSystemUpdateEvent().GetResultJson()) > 0) && c.RecoveryRedeploy != nil {
			if claimed, claimErr := c.Repository.ClaimRecoveryRedeploy(ctx, id); claimErr == nil && claimed {
				// The redeploy records its own outcome (success, pending,
				// not_needed or a fixed failure code), so a failure here must
				// not write a second, unbounded code.
				_ = c.RecoveryRedeploy(ctx, id)
			}
		}
		if message.GetCapabilities() != nil {
			_ = c.maybeAutoApplyTuning(ctx, id, message.GetCapabilities(), wasEmptyCaps)
		}
		settingsSession.record(message, message.Sequence > lastSequence)
		if updateSupported {
			if err := c.coreUpdateCapabilitiesStored(ctx, id, message, coreUpdates); err != nil {
				return failure(codes.Internal, "stale core update closure failed", err)
			}
		}
		if heartbeat := message.GetHeartbeat(); heartbeat != nil && c.GuardTargetAlert != nil && message.Sequence > lastSequence {
			for _, notice := range c.guardAlerts.ObserveWith(id, heartbeat.Cores, c.GuardTargetDescribe) {
				switch {
				case !notice.Recovered:
					c.GuardTargetAlert(id, notice.Text)
				case c.GuardTargetRecovered != nil:
					c.GuardTargetRecovered(id, notice.Text)
				}
			}
		}
		if message.GetHeartbeat() != nil {
			c.notifyHeartbeat(id)
		}
		if c.Notify != nil && (message.GetAgentUpdateResult() != nil || message.GetHealthCheckResult() != nil || message.GetAgentSystemUpdateEvent() != nil) {
			c.Notify(id)
		}
		if result := message.GetApplyResult(); result != nil && !ignoredApply && c.DeploymentNotify != nil {
			c.DeploymentNotify(result.Revision)
		}
		if confirmedRevision != 0 && c.DeploymentNotify != nil {
			c.DeploymentNotify(confirmedRevision)
		}
		if c.DashboardNotify != nil && message.Sequence > lastSequence && (message.GetAccessBatch() != nil || message.GetTrafficBatch() != nil || message.GetConnectionStatus() != nil) {
			c.DashboardNotify()
		}

		c.Liveness.SendingAck(session, packet.receipt)
		if err := send(&pb.Ack{AgentSequence: accepted, AgentSystemUpdateAckJson: systemAck, AccessBatchId: accessBatchID, TrafficBatchId: trafficBatchID, TrafficQueueId: message.GetTrafficBatch().GetQueueId(), TrafficDeliverySeq: message.GetTrafficBatch().GetDeliverySeq()}); err != nil {
			return err
		}
		c.Liveness.Complete(session, packet.receipt)
		if draining {
			continue
		}
		// Gates are volatile, refreshed on the live stream, and never queued for
		// an older peer. Reconnection starts a fresh refresh cycle.
		if err := sendGates(); err != nil {
			return err
		}
		if systemSupported && message.GetAgentSystemUpdateEvent() == nil {
			command, err := c.AgentSystemUpdates.PendingAgentSystemUpdate(ctx, id)
			if err != nil {
				return status.Error(codes.Internal, err.Error())
			}
			if command != nil {
				if err := send(command); err != nil {
					return err
				}
				continue
			}
		}
		// Existing worker requests retain their node reservation until completion.
		if agentUpdateSupported && message.GetAgentUpdateResult() == nil {
			command, err := c.AgentUpdates.PendingAgentUpdate(ctx, id)
			if err != nil {
				return status.Error(codes.Internal, "Agent update command unavailable")
			}
			if command != nil {
				request, err := release.DecodeAgentUpdateRequest(command.RequestJson)
				if err != nil {
					return status.Error(codes.Internal, "invalid Agent command")
				}
				if request.Operation == "recover" && !agentRecoverySupported {
					continue
				}
				if err := send(command); err != nil {
					return err
				}
				continue
			}
		}
		if c.AgentUpdates != nil {
			reserved, err := c.AgentUpdates.AgentUpdateReserved(ctx, id)
			if err != nil {
				return status.Error(codes.Internal, "Agent update reservation unavailable")
			}
			if reserved {
				continue
			}
		}
		if command, err := c.Repository.pendingTuning(ctx, id); err != nil {
			return status.Error(codes.Internal, "tuning command unavailable")
		} else if command != nil && command.RequestId != sentTuningID {
			current, err := c.Repository.GetForCoreSelection(ctx, id)
			if err != nil {
				return err
			}
			if command.InstallMissingModules && !current.Capabilities.GetHost().GetTuningModuleInstallSupported() {
				if err := c.Repository.unconfirmTuning(ctx, id); err != nil {
					return status.Error(codes.Internal, "cannot retire unsupported module request")
				}
			} else if current.Capabilities.GetTuningSupported() {
				sentTuningID = command.RequestId
				if err = send(command); err != nil {
					return err
				}
			}
		}
		if first.GetHello().TcpProbeSupported {
			command, err := c.Repository.pendingTCPProbe(ctx, id)
			if err != nil {
				return status.Error(codes.Internal, "TCP probe unavailable")
			}
			if command != nil {
				if err := send(command); err != nil {
					return err
				}
			}
		}
		if healthCheckSupported {
			command, err := c.Repository.pendingHealthCheck(ctx, id)
			if err != nil {
				return status.Error(codes.Internal, "health command unavailable")
			}
			if command != nil {
				if err := send(command); err != nil {
					return err
				}
				continue
			}
		}
		if c.Deployment != nil && message.GetApplyResult() == nil {
			if multiSupported {
				if handler, ok := c.CoreUpdates.(interface {
					PendingRemoveCore(context.Context, string) (*pb.RemoveCoreCommand, error)
				}); ok {
					command, err := handler.PendingRemoveCore(ctx, id)
					if err != nil {
						return status.Error(codes.Internal, "core removal unavailable")
					}
					if command != nil {
						if err := send(command); err != nil {
							return err
						}
					}
				}
			}
			if updateSupported && message.GetCoreUpdateResult() == nil {
				command, err := c.CoreUpdates.PendingCoreUpdate(ctx, id)
				if err != nil {
					return status.Error(codes.Internal, "core update command unavailable")
				}
				if command != nil {
					if err := send(command); err != nil {
						return err
					}
					continue
				}
			}
			rollback, err := c.Deployment.PendingRollback(ctx, id)
			if err != nil {
				return status.Error(codes.Internal, "pending rollback unavailable")
			}
			if rollback != nil {
				allowed, err := c.canDispatchRollback(ctx, id, rollback, settingsSession)
				if err != nil {
					return status.Error(codes.Internal, "rollback settings unavailable")
				}
				if !allowed {
					continue
				}
				if rollback.RestartCurrent && !restartSupported {
					if err := c.Deployment.Result(ctx, id, &pb.ApplyResult{CommandId: rollback.CommandId, Revision: rollback.Revision, Code: "restart_unsupported"}); err != nil {
						return status.Error(codes.FailedPrecondition, "unsupported restart receipt failed")
					}
					continue
				}
				if err := send(rollback); err != nil {
					return err
				}
				continue
			}
			command, err := c.Deployment.Pending(ctx, id)
			if err != nil {
				return status.Error(codes.Internal, "pending deployment unavailable")
			}
			if command != nil {
				allowed, err := c.canDispatchApply(ctx, id, command, settingsSession)
				if err != nil {
					return status.Error(codes.Internal, "deployment settings unavailable")
				}
				if !allowed {
					continue
				}
				if err := send(command); err != nil {
					return err
				}
			}
		}
	}
}

func validateMessage(id string, message *pb.AgentMessage) error {
	if message.NodeId != id || message.Sequence == 0 || message.Sequence > math.MaxInt64 || message.MessageId == "" || len(message.MessageId) > 128 || message.Timestamp == nil || message.Timestamp.CheckValid() != nil {
		return errors.New("invalid message envelope")
	}
	if batch := message.GetAccessBatch(); batch != nil {
		if len(batch.BatchJson) == 0 || len(batch.BatchJson) > 1<<20 {
			return errors.New("invalid access batch size")
		}
		return nil
	}
	if event := message.GetAgentSystemUpdateEvent(); event != nil {
		if len(event.ProgressJson)+len(event.ResultJson)+len(event.LogChunkJson) > 1<<20 {
			return errors.New("system update event exceeds transport limit")
		}
		return nil
	}
	if result := message.GetCoreUpdateResult(); result != nil {
		r, err := release.DecodeCoreUpdateResult(result.ResultJson)
		if err != nil || r.NodeID != id {
			return errors.New("invalid core update result")
		}
		return nil
	}
	if result := message.GetAgentUpdateResult(); result != nil {
		r, err := release.DecodeUpdateResult(result.ResultJson)
		if err != nil || r.NodeID != id {
			return errors.New("invalid Agent update result")
		}
		return nil
	}
	if batch := message.GetTrafficBatch(); batch != nil {
		if len(batch.BatchJson) == 0 || len(batch.BatchJson) > 1<<20 {
			return errors.New("invalid traffic batch size")
		}
		return nil
	}
	if confirmation := message.GetTrafficConfirmation(); confirmation != nil {
		if confirmation.ConfirmedSeq > math.MaxInt64 {
			return errors.New("invalid traffic confirmation progress")
		}
		return (traffic.Delivery{QueueID: confirmation.QueueId, Sequence: 1}).Validate()
	}
	if message.GetFinalUsageBatch() != nil {
		// Old Agents may still emit final-usage batches. The concept is removed,
		// so accept and ignore the message rather than failing the stream.
		return nil
	}
	if result := message.GetRemoveCoreResult(); result != nil {
		return validateRemoveResult(result)
	}
	if status := message.GetConnectionStatus(); status != nil {
		if len(status.Cores) > 2 {
			return errors.New("too many core snapshots")
		}
		for _, core := range status.Cores {
			if core == nil || !CoreNameValid(core.Name) || len(core.SnapshotJson) > traffic.MaxConnectionSnapshotBytes {
				return errors.New("invalid core snapshot")
			}
		}
		// A malformed or oversized live connection snapshot must never fail the
		// stream; the handler re-decodes and ignores anything invalid. Only the
		// envelope size is enforced here.
		if len(status.SnapshotJson) > traffic.MaxConnectionSnapshotBytes {
			return errors.New("invalid connection snapshot size")
		}
		return nil
	}
	if batch := message.GetOutboundHealth(); batch != nil {
		if len(batch.Items) > 64 {
			return errors.New("outbound health batch limit exceeded")
		}
		return nil
	}
	if result := message.GetApplyResult(); result != nil {
		if result.Revision < 0 || result.Revision == 0 && result.CommandId == "" || len(result.Code) > 64 || len(result.CommandId) > 128 || result.Success && result.RolledBack {
			return errors.New("invalid deployment result")
		}
		return nil
	}
	if heartbeat := message.GetHeartbeat(); heartbeat != nil {
		if err := validateCoreStatuses(heartbeat.Cores); err != nil {
			return err
		}
		if err := validateHostMetrics(heartbeat); err != nil {
			return err
		}
		if err := validateTrafficSourceStatus(heartbeat.TrafficSourceStatus); err != nil {
			return err
		}
		if collector := heartbeat.CollectorStatus; collector != nil {
			process, err := hex.DecodeString(collector.ProcessId)
			if err != nil || len(process) != 16 || hex.EncodeToString(process) != collector.ProcessId || collector.StartedAt == nil || collector.ObservedAt == nil || collector.StartedAt.CheckValid() != nil || collector.ObservedAt.CheckValid() != nil || collector.StartedAt.AsTime().After(collector.ObservedAt.AsTime()) || collector.PendingObservations > 2048 || collector.AggregatedRollups > 10000 {
				return errors.New("invalid collector observation")
			}
			if collector.Status != "ok" && collector.Status != "observation_loss" && collector.Status != "persistence_degraded" {
				return errors.New("invalid collector status")
			}
			if err := validateCollectorLossStatus(collector.PersistedLoss, collector); err != nil {
				return err
			}
			if collector.Status == "ok" && (collector.DroppedAllowedObservations != 0 || collector.DroppedBlockedObservations != 0 || collector.RejectedObservations != 0 || collector.CountersSaturated) {
				return errors.New("collector loss cannot be reported healthy")
			}
			for _, stamp := range []*timestamppb.Timestamp{collector.LastFlushAt, collector.LastFlushSuccessAt} {
				if stamp != nil && (stamp.CheckValid() != nil || stamp.AsTime().Before(collector.StartedAt.AsTime()) || stamp.AsTime().After(collector.ObservedAt.AsTime().Add(time.Second))) {
					return errors.New("invalid collector flush time")
				}
			}
		}
		if spool := heartbeat.SpoolStatus; spool != nil {
			if spool.FailureCode != "" {
				if spool.Measured {
					return errors.New("invalid spool failure classification")
				}
				switch spool.FailureCode {
				case "queue_unavailable", "capacity_unavailable", "capacity_invalid", "access_head_unavailable", "access_head_invalid", "traffic_head_unavailable", "traffic_head_invalid", "observation_timeout", "observation_interrupted":
				default:
					return errors.New("invalid spool failure classification")
				}
			}
			if spool.ObservedAt == nil || spool.ObservedAt.CheckValid() != nil {
				return errors.New("invalid spool observation time")
			}
			if spool.Measured {
				if spool.Status != "ok" && spool.Status != "near_capacity" && spool.Status != "capacity_exceeded" || spool.DiskLimit < 1 || spool.DatabaseLimit < 1 || spool.DiskLimit > 1<<30 || spool.DatabaseLimit > spool.DiskLimit || spool.DiskBytes > 1<<40 || spool.DatabaseBytes > 1<<40 || spool.PayloadBytes > 1<<40 {
					return errors.New("invalid spool capacity observation")
				}
			} else if spool.Status != "unavailable" || spool.DiskBytes != 0 || spool.PayloadBytes != 0 || spool.DiskLimit != 0 || spool.DatabaseBytes != 0 || spool.DatabaseLimit != 0 || spool.PendingBatches != 0 || spool.DroppedAllowedRollups != 0 {
				return errors.New("unmeasured spool must not contain invented counters")
			}
		}
		if heartbeat.GetActiveConnectionsMeasured() {
			if heartbeat.ActiveConnections > 100000000 || heartbeat.ActiveConnectionsScope != traffic.ConnectionScope || heartbeat.ActiveConnectionsObservedAt == nil || heartbeat.ActiveConnectionsObservedAt.CheckValid() != nil {
				return errors.New("invalid measured connections")
			}
		}
		if heartbeat.UploadBytes > 1<<50 || heartbeat.DownloadBytes > 1<<50 {
			return errors.New("invalid node traffic total")
		}
		if !validCoreError(heartbeat.CoreError) {
			return errors.New("invalid core health code")
		}
		if heartbeat.CoreError != "" && (heartbeat.CoreHealthy == nil || heartbeat.GetCoreHealthy()) {
			return errors.New("core health error requires an unhealthy observation")
		}
		for _, value := range []float64{heartbeat.GetCpuPercent(), heartbeat.GetMemoryPercent(), heartbeat.GetDiskPercent()} {
			if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 100 {
				return errors.New("invalid resource percentage")
			}
		}
		if err := validateK2bMetrics(heartbeat); err != nil {
			return err
		}
		if heartbeat.PublicIp != "" && net.ParseIP(heartbeat.PublicIp) == nil {
			return errors.New("invalid public IP")
		}
		if err := validateSourceAddressStatus(heartbeat.SourceAddressStatus); err != nil {
			return err
		}
		if err := validateHostListStatus(heartbeat.HostListStatus); err != nil {
			return err
		}
		if heartbeat.CurrentRevision < 0 || heartbeat.SuccessfulRevision < 0 {
			return errors.New("invalid revision")
		}
		return nil
	}
	if capabilities := message.GetCapabilities(); capabilities != nil {
		if err := validateMultiCapabilities(capabilities); err != nil {
			return err
		}
		if len(capabilities.Protocols) > 16 || len(capabilities.CoreVersion) > 64 {
			return errors.New("invalid core capabilities")
		}
		if capabilities.CoreName != "" && !CoreNameValid(capabilities.CoreName) {
			return errors.New("unsupported core")
		}
		seen := map[string]bool{}
		for _, ability := range capabilities.Protocols {
			// validateMultiCapabilities runs every Capabilities.cores entry through
			// here, and the GOST entry advertises only "forward".
			if ability == nil || !strings.Contains("|http|socks5|shadowsocks|vless|trojan|wireguard|hysteria2|tuic|tun|forward|", "|"+ability.Protocol+"|") || seen[ability.Protocol] {
				return errors.New("invalid protocol capability")
			}
			seen[ability.Protocol] = true
		}
		return nil
	}
	if result := message.GetHealthCheckResult(); result != nil {
		if result.Id == "" || len(result.Id) > 128 || result.Revision < 1 || result.ObservedAt == nil || result.ObservedAt.CheckValid() != nil {
			return errors.New("invalid health result")
		}
		return nil
	}
	if result := message.GetTuningResult(); result != nil {
		return validateTuningResult(result)
	}
	if r := message.GetTcpProbeResult(); r != nil && r.Id != "" && len(r.Id) <= 128 {
		return nil
	}
	return errors.New("unsupported agent message")
}
