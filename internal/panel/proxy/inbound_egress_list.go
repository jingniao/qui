package proxy

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"proxycontrol/internal/panel/node"
	"proxycontrol/pkg/contracts/desiredstate"
)

// effectiveInboundEgress merges the optional egress mode and list of a save
// with the stored values, the way the repository will store them.
func (s *Service) effectiveInboundEgress(ctx context.Context, id string, input InboundInput) (string, node.StoredEgressList, error) {
	mode, list := desiredstate.EgressModeAll, node.EmptyStoredEgressList()
	if id != "" && (input.EgressSourceMode == nil || input.EgressSourceList == nil) {
		old, err := s.Repository.Inbound(ctx, id, true)
		if err != nil {
			return "", list, err
		}
		mode, list = old.EgressSourceMode, old.EgressSourceList
	}
	if input.EgressSourceMode != nil {
		mode = strings.TrimSpace(*input.EgressSourceMode)
	}
	if input.EgressSourceList != nil {
		list = *input.EgressSourceList
	}
	if input.EgressSourceIP == "" {
		mode, list = desiredstate.EgressModeAll, node.EmptyStoredEgressList()
	}
	return mode, list, nil
}

// inboundEgress returns the egress mode and expanded list an inbound is
// published with. Snapshot and InboundDraft both use it, so the draft compares
// equal to what was published.
func (s *Service) inboundEgress(ctx context.Context, n node.Node, record Inbound) (string, *desiredstate.EgressList, error) {
	if record.EgressSourceMode == desiredstate.EgressModeAll {
		return desiredstate.EgressModeAll, nil, nil
	}
	if len(record.EgressSourceList.ServiceIDs) == 0 {
		return record.EgressSourceMode, record.EgressSourceList.Desired(), nil
	}
	if s.Networks == nil {
		return "", nil, errors.New("network resolver unavailable: an inbound egress list references service sets")
	}
	list, err := s.Networks.ResolveInboundEgressList(ctx, n, record.EgressSourceList)
	if err != nil {
		return "", nil, fmt.Errorf("入站「%s」（%s）：%w", record.Name, record.ID, err)
	}
	return record.EgressSourceMode, list, nil
}

// renderInbound is renderInboundBase plus the inbound egress list.
func (s *Service) renderInbound(ctx context.Context, n node.Node, record Inbound) (desiredstate.Inbound, error) {
	inbound, err := renderInboundBase(n, record)
	if err != nil {
		return inbound, err
	}
	inbound.EgressSourceMode, inbound.EgressSourceList, err = s.inboundEgress(ctx, n, record)
	return inbound, err
}

// DescribeGateError replaces an Xray egress list conflict from
// node.RequireOutboundSourceSupport with the resolver's explanation; any other
// error is returned unchanged.
func DescribeGateError(ctx context.Context, resolver NetworkResolver, nodeID string, err error) error {
	var conflict *desiredstate.EgressListXrayConflictError
	if resolver == nil || !errors.As(err, &conflict) {
		return err
	}
	return resolver.DescribeEgressConflict(ctx, nodeID, conflict)
}
