package proxy

import (
	"context"
	"errors"
)

// TunnelStart names a tunnel publication that was started without waiting for
// its terminal result, so a background operation can follow it across panel
// restarts. Servers keeps the plan order the result is reported in.
type TunnelStart struct {
	BatchID string            `json:"batchId"`
	Servers []GostInstallNode `json:"servers"`
}

// tunnelStarter starts a prepared tunnel batch without waiting for it.
type tunnelStarter interface {
	StartTunnelPublication(context.Context, string, string, string, []NodeSnapshot) error
}

// StartTunnelPublication prepares and starts the same publication
// PublishTunnels performs, but returns once the batch is started. The batch is
// finalized by TunnelPublicationOutcome or the background reconciliation.
func (s *Service) StartTunnelPublication(ctx context.Context, selection PublishSelection, author string, users AccessReader) (TunnelStart, error) {
	start := TunnelStart{Servers: []GostInstallNode{}}
	deploy, ok := s.Deploy.(TunnelDeployer)
	starter, startable := s.Deploy.(tunnelStarter)
	if !ok || !startable {
		return start, errors.New("tunnel deployment unavailable")
	}
	s.canvasMu.Lock()
	p, batchID, snapshots, err := s.prepareTunnelPublication(ctx, selection, author, users, deploy)
	s.canvasMu.Unlock()
	if err != nil {
		if batchID != "" {
			err = errors.Join(err, s.abortTunnelPreparation(context.WithoutCancel(ctx), batchID))
		}
		return start, err
	}
	start.BatchID = batchID
	start.Servers = tunnelServers(p.view.Servers)
	if err := starter.StartTunnelPublication(ctx, batchID, tunnelBatchName, author, snapshots); err != nil {
		// A failed start has no remote effects.
		return start, errors.Join(err, s.abortTunnelPreparation(context.WithoutCancel(ctx), batchID))
	}
	return start, nil
}

// TunnelPublicationOutcome reports a started publication. finished is false
// while the batch still runs; the result then lists every server as publishing.
func (s *Service) TunnelPublicationOutcome(ctx context.Context, start TunnelStart) (PublishResult, bool, error) {
	deploy, ok := s.Deploy.(TunnelDeployer)
	if !ok {
		return PublishResult{}, false, errors.New("tunnel deployment unavailable")
	}
	finished, err := s.FinalizeTunnelPublication(ctx, start.BatchID)
	if err != nil {
		return PublishResult{}, false, err
	}
	deployed, err := deploy.TunnelPublicationResult(ctx, start.BatchID)
	if err != nil {
		return PublishResult{}, false, err
	}
	result, err := s.tunnelPublishResult(ctx, deploy, start.BatchID, start.Servers, deployed, finished)
	return result, finished, err
}

// TunnelFailure exposes a refused tunnel operation's HTTP status, code,
// message and details to callers outside this package that report it.
func TunnelFailure(err error) (status int, code, message string, details map[string]any, ok bool) {
	var e *tunnelError
	if !errors.As(err, &e) {
		return 0, "", "", nil, false
	}
	return e.Status, e.Code, e.Message, e.Details, true
}
