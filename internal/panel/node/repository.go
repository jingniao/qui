package node

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"proxycontrol/internal/platform/db"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"modernc.org/sqlite"
	"proxycontrol/internal/panel/geoip"
	"proxycontrol/internal/platform/vault"
	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
)

var ErrToken = errors.New("invalid, expired or consumed enrollment token")
var ErrIdentity = errors.New("invalid or revoked node identity")
var ErrSequence = errors.New("message sequence is not consecutive")
var ErrNotFound = errors.New("node not found")
var ErrNodeEnrolled = errors.New("node is already enrolled")
var ErrNodeInUse = errors.New("node is still referenced by configuration")
var ErrNodeNotPending = errors.New("node is not pending")

// SQLite reports a refused delete either as SQLITE_CONSTRAINT or, when extended
// result codes are on, as SQLITE_CONSTRAINT_FOREIGNKEY.
const (
	sqliteConstraint           = 19
	sqliteConstraintForeignKey = 787
)

// StoredEgressList is the panel's stored representation of a node or host
// egress destination list. Unlike desiredstate.EgressList, it records
// referenced service set IDs rather than expanded native rule sets.
type StoredEgressList struct {
	Domains    []string `json:"domains"`
	Suffixes   []string `json:"suffixes"`
	Keywords   []string `json:"keywords"`
	CIDRs      []string `json:"cidrs"`
	ServiceIDs []string `json:"serviceIds"`
}

func emptyStoredEgressList() StoredEgressList {
	return StoredEgressList{
		Domains:    []string{},
		Suffixes:   []string{},
		Keywords:   []string{},
		CIDRs:      []string{},
		ServiceIDs: []string{},
	}
}

func (l StoredEgressList) normalized() StoredEgressList {
	if l.Domains == nil {
		l.Domains = []string{}
	}
	if l.Suffixes == nil {
		l.Suffixes = []string{}
	}
	if l.Keywords == nil {
		l.Keywords = []string{}
	}
	if l.CIDRs == nil {
		l.CIDRs = []string{}
	}
	if l.ServiceIDs == nil {
		l.ServiceIDs = []string{}
	}
	return l
}

func cloneStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	return append([]string(nil), values...)
}

func (l StoredEgressList) desired() *desiredstate.EgressList {
	return &desiredstate.EgressList{
		Domains:  cloneStrings(l.Domains),
		Suffixes: cloneStrings(l.Suffixes),
		Keywords: cloneStrings(l.Keywords),
		CIDRs:    cloneStrings(l.CIDRs),
	}
}

func decodeStoredEgressList(raw string) (StoredEgressList, error) {
	var list StoredEgressList
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return StoredEgressList{}, err
	}
	return list.normalized(), nil
}

func encodeStoredEgressList(mode string, list StoredEgressList) (string, error) {
	if mode == desiredstate.EgressModeAll {
		return "{}", nil
	}
	data, err := json.Marshal(list.normalized())
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func dbToEgressMode(raw string) string {
	if raw == "all" {
		return desiredstate.EgressModeAll
	}
	return raw
}

func egressModeToDB(mode string) string {
	if mode == desiredstate.EgressModeAll {
		return "all"
	}
	return mode
}

type Repository struct {
	RecoveryUpdates interface {
		SupersedeNodeUpdates(context.Context, *sql.Tx, string) error
	}
	IdentityInvalidated func(string)
	Liveness            *Liveness
	GroupsChanged       func()
	RelayDeletion       RelayDeletion
	Database            *sql.DB
	Vault               *vault.Vault
	CertificateAudit    interface {
		RecordNodeCertificate(context.Context, *sql.Tx, string, string) error
	}
	// Timezone reads the explicit panel zone inside a caller's transaction. It
	// is injected at composition because this package must not import system.
	Timezone      func(context.Context, *sql.Tx) (string, error)
	AdviceSources AdviceSources
}
type Node struct {
	PersistedStatus          string          `json:"persistedStatus"`
	Liveness                 LivenessFact    `json:"liveness"`
	RelayCleanupPending      bool            `json:"relayCleanupPending"`
	RelayCleanupCode         string          `json:"relayCleanupCode"`
	CoreSelectionBlocked     []string        `json:"coreSelectionBlocked"`
	AllowSubscription        bool            `json:"allowSubscription"`
	Maintenance              bool            `json:"maintenance"`
	TuningAdviceCount        int             `json:"tuningAdviceCount"`
	PublicIPManual           bool            `json:"-"`
	PublicAddresses          []PublicAddress `json:"publicAddresses"`
	PublicIPSelected         string          `json:"publicIpSelected"`
	PublicIPSelectionMissing bool            `json:"publicIpSelectionMissing"`
	ID                       string          `json:"id"`
	Name                     string          `json:"name"`
	Status                   string          `json:"status"`
	Enabled                  bool            `json:"enabled"`
	Hostname                 string          `json:"hostname"`
	OS                       string          `json:"os"`
	AgentVersion             string          `json:"agentVersion"`
	PublicIP                 string          `json:"publicIp"`
	PublicIPSource           string          `json:"publicIpSource"`
	// CountryCode is the ISO 3166-1 alpha-2 country of PublicIP from the
	// embedded offline table (internal/panel/geoip), "" when unknown. Derived on
	// read, never stored.
	CountryCode        string           `json:"countryCode"`
	ConnectHost        string           `json:"connectHost"`
	OutboundSourceIP   string           `json:"outboundSourceIp"`
	OutboundInterface  string           `json:"outboundInterface"`
	HostSourceIPv4     string           `json:"hostSourceIpv4"`
	HostSourceIPv6     string           `json:"hostSourceIpv6"`
	OutboundSourceMode string           `json:"outboundSourceMode"`
	OutboundSourceList StoredEgressList `json:"outboundSourceList"`
	HostSourceMode     string           `json:"hostSourceMode"`
	HostSourceList     StoredEgressList `json:"hostSourceList"`
	LastHeartbeat      string           `json:"lastHeartbeat"`
	// OfflineAfterSeconds controls display only; control availability stays independent.
	OfflineAfterSeconds        int              `json:"offlineAfterSeconds"`
	LastSequence               uint64           `json:"lastSequence"`
	Capabilities               *pb.Capabilities `json:"capabilities"`
	Heartbeat                  *pb.Heartbeat    `json:"heartbeat"`
	CreatedAt                  string           `json:"createdAt"`
	DeletedAt                  string           `json:"deletedAt"`
	AgentSystemUpdateSupported bool             `json:"agentSystemUpdateSupported"`
	AgentSystemUpdateError     string           `json:"agentSystemUpdateError"`
	AgentBootstrapVersion      string           `json:"agentBootstrapVersion"`
	AgentUpdateSupported       bool             `json:"agentUpdateSupported"`
	Tags                       []string         `json:"tags"`
	// GostCoreSupported is Hello.gost_core_supported: the Agent can install GOST.
	GostCoreSupported bool `json:"gostCoreSupported"`
	// NginxCoreSupported is Hello.nginx_core_supported: the Agent can install the
	// Nginx Reality SNI guard core.
	NginxCoreSupported bool `json:"nginxCoreSupported"`
}

// Network converts the node's stored outbound network settings to the desired
// state shape without expanding service set references. In list mode the list
// pointer is non-nil even when a node list only references service sets; in
// all-traffic mode the list pointer is nil.
func (n Node) Network() desiredstate.Network {
	network := desiredstate.Network{
		OutboundSourceIP:   n.OutboundSourceIP,
		OutboundInterface:  n.OutboundInterface,
		HostSourceIPv4:     n.HostSourceIPv4,
		HostSourceIPv6:     n.HostSourceIPv6,
		OutboundSourceMode: n.OutboundSourceMode,
		HostSourceMode:     n.HostSourceMode,
	}
	if network.OutboundListed() {
		network.OutboundSourceList = n.OutboundSourceList.desired()
	}
	if network.HostListed() {
		network.HostSourceList = n.HostSourceList.desired()
	}
	return network
}

func timestamp(value time.Time) string { return value.UTC().Format("2006-01-02T15:04:05.000000000Z") }
func Hash(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}
func RandomID() (string, error) {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func (r *Repository) CreateEnrollment(ctx context.Context, name string, args ...any) (Node, string, time.Time, error) {
	var connectHost string
	var duration time.Duration
	for _, arg := range args {
		switch v := arg.(type) {
		case string:
			connectHost = v
		case time.Duration:
			duration = v
		}
	}
	id, err := RandomID()
	if err != nil {
		return Node{}, "", time.Time{}, err
	}
	token, err := RandomID()
	if err != nil {
		return Node{}, "", time.Time{}, err
	}
	now := time.Now().UTC()
	expires := now.Add(duration)
	n := Node{ID: id, Name: name, Status: "pending", Enabled: true, AllowSubscription: true, CreatedAt: timestamp(now), ConnectHost: connectHost, OutboundSourceList: emptyStoredEgressList(), HostSourceList: emptyStoredEgressList()}
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return Node{}, "", expires, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO nodes(id,name,status,created_at,connect_host) VALUES(?,?,?,?,?)", id, name, "pending", n.CreatedAt, connectHost); err != nil {
		return Node{}, "", expires, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO node_enrollment_tokens(token_hash,node_id,expires_at) VALUES(?,?,?)", Hash(token), id, timestamp(expires)); err != nil {
		return Node{}, "", expires, err
	}
	if err := tx.Commit(); err != nil {
		return Node{}, "", expires, err
	}
	return n, token, expires, nil
}

func (r *Repository) ReissueEnrollment(ctx context.Context, nodeID string, duration time.Duration) (Node, string, time.Time, error) {
	token, err := RandomID()
	if err != nil {
		return Node{}, "", time.Time{}, err
	}
	now := time.Now().UTC()
	expires := now.Add(duration)
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return Node{}, "", expires, err
	}
	defer tx.Rollback()
	var n Node
	n, err = scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM nodes WHERE id=?", nodeID))
	if errors.Is(err, sql.ErrNoRows) {
		return Node{}, "", expires, ErrNotFound
	}
	if err != nil {
		return Node{}, "", expires, err
	}
	if n.DeletedAt != "" {
		return Node{}, "", expires, ErrNodeNotPending
	}
	if n.Status != "pending" {
		return Node{}, "", expires, ErrNodeNotPending
	}
	var identityCount int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM node_identities WHERE node_id=?", nodeID).Scan(&identityCount); err != nil {
		return Node{}, "", expires, err
	}
	if identityCount != 0 {
		return Node{}, "", expires, ErrNodeNotPending
	}
	if _, err := tx.ExecContext(ctx, "UPDATE node_enrollment_tokens SET consumed_at=? WHERE node_id=? AND consumed_at IS NULL", timestamp(now), nodeID); err != nil {
		return Node{}, "", expires, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO node_enrollment_tokens(token_hash,node_id,expires_at) VALUES(?,?,?)", Hash(token), nodeID, timestamp(expires)); err != nil {
		return Node{}, "", expires, err
	}
	if err := tx.Commit(); err != nil {
		return Node{}, "", expires, err
	}
	return n, token, expires, nil
}

func (r *Repository) EnrollmentNode(ctx context.Context, hash string) (string, error) {
	id, _, err := r.EnrollmentNodePurpose(ctx, hash)
	return id, err
}

func (r *Repository) EnrollmentNodePurpose(ctx context.Context, hash string) (string, string, error) {
	var id string
	var purpose string
	err := r.Database.QueryRowContext(ctx, "SELECT t.node_id,t.purpose FROM node_enrollment_tokens t JOIN nodes n ON n.id=t.node_id WHERE t.token_hash=? AND t.consumed_at IS NULL AND t.expires_at>? AND n.enabled=1 AND coalesce(n.deleted_at,'')=''", hash, timestamp(time.Now())).Scan(&id, &purpose)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrToken
	}
	return id, purpose, err
}

func (r *Repository) ConsumeEnrollment(ctx context.Context, hash, id, hostname, os, version, certificate, fingerprint string, expiry time.Time) error {
	return r.consumeEnrollment(ctx, hash, id, hostname, os, version, certificate, fingerprint, expiry, nil)
}
func (r *Repository) consumeEnrollment(ctx context.Context, hash, id, hostname, os, version, certificate, fingerprint string, expiry time.Time, receipt *enrollmentReceipt) error {
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	consumedAt := timestamp(time.Now())
	if receipt != nil {
		consumedAt = receipt.CreatedAt
	}
	var purpose string
	if err := tx.QueryRowContext(ctx, "SELECT purpose FROM node_enrollment_tokens WHERE token_hash=?", hash).Scan(&purpose); errors.Is(err, sql.ErrNoRows) {
		return ErrToken
	} else if err != nil {
		return err
	}
	if purpose == "recover" {
		if receipt == nil {
			return ErrToken
		}
		if err := r.consumeRecoveryTx(ctx, tx, hash, id, receipt); err != nil {
			return err
		}
		return tx.Commit()
	}
	result, err := tx.ExecContext(ctx, "UPDATE node_enrollment_tokens SET consumed_at=? WHERE token_hash=? AND node_id=? AND purpose='enroll' AND consumed_at IS NULL AND expires_at>? AND EXISTS(SELECT 1 FROM nodes WHERE nodes.id=node_id AND enabled=1)", consumedAt, hash, id, timestamp(time.Now()))
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrToken
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO node_identities(node_id,certificate_pem,fingerprint,expires_at) VALUES(?,?,?,?)", id, certificate, fingerprint, timestamp(expiry)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE nodes SET hostname=?,operating_system=?,agent_version=?,status='offline' WHERE id=? AND enabled=1", hostname, os, version, id); err != nil {
		return err
	}
	if receipt != nil {
		if _, err := tx.ExecContext(ctx, "INSERT INTO node_enrollment_receipts("+enrollmentReceiptColumns+") VALUES(?,?,?,?,?,?,?,?,?,?,?,?)", receipt.TokenHash, receipt.NodeID, receipt.RequestDigest, receipt.PublicKeyDigest, receipt.Hostname, receipt.OS, receipt.AgentVersion, receipt.CertificatePEM, receipt.Fingerprint, receipt.CAPEM, receipt.ExpiresAt, receipt.CreatedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Repository) ValidateIdentity(ctx context.Context, id, fingerprint string) error {
	var retired int
	if err := r.Database.QueryRowContext(ctx, "SELECT count(*) FROM node_identity_retirements WHERE fingerprint=? AND node_id=?", fingerprint, id).Scan(&retired); err == nil && retired != 0 {
		return ErrIdentity
	}
	var enabled int
	err := r.Database.QueryRowContext(ctx, "SELECT n.enabled FROM node_identities i JOIN nodes n ON n.id=i.node_id WHERE i.node_id=? AND i.fingerprint=? AND i.revoked_at IS NULL AND i.expires_at>?", id, fingerprint, timestamp(time.Now())).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) || err == nil && enabled != 1 {
		return r.activateRenewal(ctx, id, fingerprint)
	}
	return err
}

func (r *Repository) LastSequence(ctx context.Context, id string) (uint64, error) {
	return scanSequence(r.Database.QueryRowContext(ctx, "SELECT "+sequenceMaterialSQL+" FROM nodes WHERE id=?", id))
}

func (r *Repository) AgentVersion(ctx context.Context, id, version string) error {
	_, err := r.Database.ExecContext(ctx, "UPDATE nodes SET agent_version=? WHERE id=?", version, id)
	return err
}

func (r *Repository) Record(ctx context.Context, id string, message *pb.AgentMessage) (uint64, error) {
	return r.record(ctx, id, "", message)
}

func (r *Repository) record(ctx context.Context, id, fingerprint string, message *pb.AgentMessage) (uint64, error) {
	if message == nil || message.Sequence == 0 || message.Sequence > uint64(1<<63-1) {
		return 0, ErrSequence
	}
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var last uint64
	var enabled bool
	var storedPublicIP, storedAddrsJSON, storedSelected string
	var publicIPManual bool
	query := "SELECT " + sequenceMaterialSQL + ",CASE WHEN typeof(enabled)='integer' AND enabled IN (0,1) THEN enabled ELSE NULL END,public_ip,public_ip_manual,public_addresses_json,public_ip_selected FROM nodes WHERE id=?"
	args := []any{id}
	if fingerprint != "" {
		// Recheck in the sequence write transaction. An old heartbeat that
		// raced recovery cannot put the newly enrolled node online.
		query += " AND EXISTS (SELECT 1 FROM node_identities i WHERE i.node_id=nodes.id AND i.fingerprint=? AND i.revoked_at IS NULL)"
		args = append(args, fingerprint)
	}
	if err := tx.QueryRowContext(ctx, query, args...).Scan(&last, &enabled, &storedPublicIP, &publicIPManual, &storedAddrsJSON, &storedSelected); err != nil {
		if fingerprint != "" && errors.Is(err, sql.ErrNoRows) {
			return 0, ErrIdentity
		}
		return 0, err
	}
	if last > uint64(1<<63-1) {
		return 0, ErrSequence
	}
	if !enabled {
		return 0, ErrIdentity
	}
	if err := checkAcceptedMessageTx(ctx, tx, id, last, message); err != nil {
		return 0, err
	}
	if message.Sequence <= last {
		return last, nil
	}
	if message.Sequence != last+1 {
		return 0, ErrSequence
	}
	now := time.Now().UTC()
	expected := last
	if heartbeat := message.GetHeartbeat(); heartbeat != nil {
		data, err := protojson.Marshal(heartbeat)
		if err != nil {
			return 0, err
		}
		status := "online"
		if heartbeat.CoreHealthy != nil && !heartbeat.GetCoreHealthy() {
			status = "degraded"
		}
		var prevCandidates []PublicAddress
		if storedAddrsJSON != "" && storedAddrsJSON != "[]" {
			_ = json.Unmarshal([]byte(storedAddrsJSON), &prevCandidates)
		}
		peerIP := peerPublicIP(ctx)
		newCandidates := mergeCandidates(prevCandidates, heartbeat.PublicAddresses, peerIP, now)
		if len(heartbeat.PublicAddresses) == 0 && heartbeat.PublicIp != "" && len(newCandidates) == 0 {
			newCandidates = mergeCandidates(prevCandidates, []*pb.PublicAddress{{Address: heartbeat.PublicIp, Interface: ""}}, peerIP, now)
		}
		newAddrsBytes, _ := json.Marshal(newCandidates)
		newAddrsJSON := string(newAddrsBytes)

		publicIP := effectivePublicIP(storedSelected, newCandidates)
		if publicIP == "" && storedSelected != "" {
			publicIP = storedSelected
		} else if publicIP == "" && storedPublicIP != "" {
			publicIP = storedPublicIP
		}

		if err := sequenceRowsChanged(tx.ExecContext(ctx, "UPDATE nodes SET status=?,last_heartbeat=?,heartbeat_json=?,public_ip=?,public_addresses_json=?,last_sequence=? WHERE id=? AND enabled=1 AND last_sequence=?", status, timestamp(time.Now()), string(data), publicIP, newAddrsJSON, message.Sequence, id, last)); err != nil {
			return 0, err
		}
		if err := recordMetricTx(ctx, tx, id, message, now); err != nil {
			return 0, err
		}
		if err := r.recordMachineTrafficTx(ctx, tx, id, message, now); err != nil {
			return 0, err
		}
		expected = message.Sequence
	}
	if capabilities := message.GetCapabilities(); capabilities != nil {
		data, err := protojson.Marshal(capabilities)
		if err != nil {
			return 0, err
		}
		if err := sequenceRowsChanged(tx.ExecContext(ctx, "UPDATE nodes SET capabilities_json=?,last_sequence=? WHERE id=? AND enabled=1 AND last_sequence=?", string(data), message.Sequence, id, expected)); err != nil {
			return 0, err
		}
		expected = message.Sequence
	}
	if err := sequenceRowsChanged(tx.ExecContext(ctx, "UPDATE nodes SET last_sequence=? WHERE id=? AND enabled=1 AND last_sequence=?", message.Sequence, id, expected)); err != nil {
		return 0, err
	}
	if result := message.GetTuningResult(); result != nil {
		if err := recordTuningTx(ctx, tx, id, result); err != nil {
			return 0, err
		}
	}
	digest, err := acceptedMessageDigest(message)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO node_accepted_messages(node_id,sequence,digest) VALUES(?,?,?) ON CONFLICT(node_id) DO UPDATE SET sequence=excluded.sequence,digest=excluded.digest", id, message.Sequence, digest); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return message.Sequence, nil
}

func (r *Repository) Offline(ctx context.Context, id string) error {
	_, err := r.Database.ExecContext(ctx, "UPDATE nodes SET status='offline' WHERE id=? AND status IN ('online','degraded')", id)
	return err
}
func (r *Repository) Update(ctx context.Context, id, name string, enabled bool) error {
	return r.UpdateSettings(ctx, id, SettingsInput{Name: name, Enabled: enabled})
}
func (r *Repository) invalidateIdentity(id string) {
	r.Liveness.Invalidate(id)
	if r.IdentityInvalidated != nil {
		r.IdentityInvalidated(id)
	}
}
func (r *Repository) Revoke(ctx context.Context, id string) error {
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE node_identities SET revoked_at=? WHERE node_id=?", timestamp(time.Now()), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM node_certificate_renewals WHERE node_id=?", id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	r.invalidateIdentity(id)
	return nil
}

const columns = "id,name,status,enabled,hostname,operating_system,agent_version,public_ip,outbound_source_ip,outbound_interface,host_source_ipv4,host_source_ipv6,outbound_source_mode,outbound_source_list_json,host_source_mode,host_source_list_json,last_heartbeat,last_sequence,capabilities_json,heartbeat_json,created_at,allow_subscription,maintenance,coalesce(deleted_at,''),public_ip_manual,connect_host,public_addresses_json,public_ip_selected,coalesce((SELECT agent_supported FROM node_update_capabilities WHERE node_id=nodes.id),0),coalesce((SELECT tags_json FROM node_meta WHERE node_id=nodes.id),'[]'),gost_core_supported,nginx_core_supported,EXISTS(SELECT 1 FROM relay_cleanup_nodes WHERE node_id=nodes.id),coalesce((SELECT last_code FROM relay_cleanup_nodes WHERE node_id=nodes.id),''),(SELECT duration_minutes*60 FROM notification_rules WHERE kind='node_offline'),coalesce((SELECT agent_system_supported FROM node_update_capabilities WHERE node_id=nodes.id),0),coalesce((SELECT agent_system_error FROM node_update_capabilities WHERE node_id=nodes.id),''),coalesce((SELECT agent_bootstrap_version FROM node_update_capabilities WHERE node_id=nodes.id),'')"

type scanner interface{ Scan(...any) error }

// storedJSON reads capabilities and heartbeats written by this or a newer panel:
// after a downgrade, fields a later version added must not hide every node.
var storedJSON = protojson.UnmarshalOptions{DiscardUnknown: true}

func scan(row scanner) (Node, error) {
	n := Node{Capabilities: &pb.Capabilities{}, Heartbeat: &pb.Heartbeat{}, PublicAddresses: []PublicAddress{}}
	var outboundMode, outboundListJSON, hostMode, hostListJSON string
	var capabilities, heartbeat, addrsJSON, tags string
	err := row.Scan(&n.ID, &n.Name, &n.Status, &n.Enabled, &n.Hostname, &n.OS, &n.AgentVersion, &n.PublicIP, &n.OutboundSourceIP, &n.OutboundInterface, &n.HostSourceIPv4, &n.HostSourceIPv6, &outboundMode, &outboundListJSON, &hostMode, &hostListJSON, &n.LastHeartbeat, &n.LastSequence, &capabilities, &heartbeat, &n.CreatedAt, &n.AllowSubscription, &n.Maintenance, &n.DeletedAt, &n.PublicIPManual, &n.ConnectHost, &addrsJSON, &n.PublicIPSelected, &n.AgentUpdateSupported, &tags, &n.GostCoreSupported, &n.NginxCoreSupported, &n.RelayCleanupPending, &n.RelayCleanupCode, &n.OfflineAfterSeconds, &n.AgentSystemUpdateSupported, &n.AgentSystemUpdateError, &n.AgentBootstrapVersion)
	if err != nil {
		return n, err
	}
	n.OutboundSourceMode = dbToEgressMode(outboundMode)
	if n.OutboundSourceList, err = decodeStoredEgressList(outboundListJSON); err != nil {
		return n, err
	}
	n.HostSourceMode = dbToEgressMode(hostMode)
	if n.HostSourceList, err = decodeStoredEgressList(hostListJSON); err != nil {
		return n, err
	}
	// The list must not fail on one bad row; the database CHECK and backup
	// validation keep stored tags well-formed.
	if n.Tags, err = DecodeTags(tags); err != nil {
		n.Tags = []string{}
	}
	if addrsJSON != "" && addrsJSON != "[]" {
		_ = json.Unmarshal([]byte(addrsJSON), &n.PublicAddresses)
	}
	if n.PublicAddresses == nil {
		n.PublicAddresses = []PublicAddress{}
	}
	n.PublicIPSource = publicIPSource(n.PublicIP, n.PublicIPSelected)
	n.CountryCode = geoip.Country(n.PublicIP)
	if n.PublicIPSelected != "" {
		missing := true
		for _, a := range n.PublicAddresses {
			if a.Address == n.PublicIPSelected {
				missing = false
				break
			}
		}
		n.PublicIPSelectionMissing = missing
	}
	if err := storedJSON.Unmarshal([]byte(capabilities), n.Capabilities); err != nil {
		return n, err
	}
	if err := storedJSON.Unmarshal([]byte(heartbeat), n.Heartbeat); err != nil {
		return n, err
	}
	if !n.Capabilities.MultiCoreSupported {
		n.Capabilities.Cores = EnabledCores(n.Capabilities)
		if n.Capabilities.CoreName != "" && n.Heartbeat.CoreHealthy != nil {
			n.Heartbeat.Cores = []*pb.CoreStatus{{Name: n.Capabilities.CoreName, Healthy: n.Heartbeat.GetCoreHealthy(), Error: n.Heartbeat.CoreError, StartedAt: n.Heartbeat.CoreStartedAt, TrafficSourceStatus: n.Heartbeat.TrafficSourceStatus}}
		}
	}
	n.PersistedStatus = n.Status
	if n.Status == "online" || n.Status == "degraded" {
		when, err := time.Parse(time.RFC3339Nano, n.LastHeartbeat)
		if err != nil || !freshHeartbeat(when, time.Now()) {
			n.Status = "offline"
		}
	}
	return n, nil
}
func (r *Repository) Get(ctx context.Context, id string) (Node, error) {
	n, err := r.GetForCoreSelection(ctx, id)
	if err != nil {
		return n, err
	}
	items := []Node{n}
	err = r.decorateTuningAdvice(ctx, items)
	return items[0], err
}

// GetForCoreSelection includes pending core changes without computing host tuning advice.
func (r *Repository) GetForCoreSelection(ctx context.Context, id string) (Node, error) {
	n, err := scan(r.Database.QueryRowContext(ctx, "SELECT "+columns+" FROM nodes WHERE id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err == nil {
		n.Liveness = r.Liveness.Snapshot(time.Now())[n.ID]
		if r.Liveness.forgetExpired(n.ID, n.PersistedStatus, n.LastHeartbeat, n.OfflineAfterSeconds, time.Now()) {
			n.Liveness = LivenessFact{}
		}
		items := []Node{n}
		err = r.decorateCoreSelection(ctx, items)
		n = items[0]
	}
	return n, err
}

// List returns live nodes unless deleted is set, which returns only the deleted
// ones. Every picker uses the default list, so a deleted node disappears from
// them without a separate query.
func (r *Repository) List(ctx context.Context, keyword string, page, size int, deleted bool) ([]Node, int, error) {
	return r.list(ctx, keyword, page, size, deleted, true)
}

// Choices preserves capabilities and core selection constraints without computing tuning advice.
func (r *Repository) Choices(ctx context.Context, keyword string, page, size int) ([]Node, int, error) {
	return r.list(ctx, keyword, page, size, false, false)
}

func (r *Repository) list(ctx context.Context, keyword string, page, size int, deleted, advice bool) ([]Node, int, error) {
	tx, err := db.BeginRead(ctx, r.Database)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Close()
	var count int
	search := "%" + keyword + "%"
	scope := "deleted_at IS NULL"
	if deleted {
		scope = "deleted_at IS NOT NULL"
	}
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM nodes WHERE "+scope+" AND (name LIKE ? OR public_ip LIKE ?)", search, search).Scan(&count); err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+columns+" FROM nodes WHERE "+scope+" AND (name LIKE ? OR public_ip LIKE ?) ORDER BY created_at,id LIMIT ? OFFSET ?", search, search, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []Node{}
	facts := r.Liveness.Snapshot(time.Now())
	for rows.Next() {
		n, err := scan(rows)
		if err != nil {
			return nil, 0, err
		}
		n.Liveness = facts[n.ID]
		if r.Liveness.forgetExpired(n.ID, n.PersistedStatus, n.LastHeartbeat, n.OfflineAfterSeconds, time.Now()) {
			n.Liveness = LivenessFact{}
		}
		items = append(items, n)
	}
	err = rows.Err()
	rows.Close()
	if err == nil {
		selection, readErr := tx.QueryContext(ctx, coreSelectionQuery)
		if readErr != nil {
			return nil, 0, readErr
		}
		err = decorateCoreSelectionRows(selection, items)
		selection.Close()
		tx.Close()
		if err == nil && advice {
			err = r.decorateTuningAdvice(ctx, items)
		}
	}
	return items, count, err
}

// LiveIDs returns the IDs of every non-deleted node, oldest first, without the
// decoration List does. Policy saving uses it to check a policy for all nodes.
func (r *Repository) LiveIDs(ctx context.Context) ([]string, error) {
	rows, err := r.Database.QueryContext(ctx, "SELECT id FROM nodes WHERE deleted_at IS NULL ORDER BY created_at,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// CancelEnrollment removes a node that has not enrolled an Agent yet. A node that
// is already enrolled, or still referenced by other configuration, is kept: the
// delete either matches no row or is refused by a foreign key. The enrollment
// tokens and node group memberships cascade with the node.
func (r *Repository) CancelEnrollment(ctx context.Context, id string) error {
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var found int
	err = tx.QueryRowContext(ctx, "SELECT 1 FROM nodes WHERE id=?", id).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := nodeInUse(ctx, tx, id); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM nodes WHERE id=? AND status='pending' AND NOT EXISTS (SELECT 1 FROM node_identities WHERE node_id=?)", id, id)
	if err != nil {
		if foreignKeyViolation(err) {
			return ErrNodeInUse
		}
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrNodeEnrolled
	}
	return tx.Commit()
}

// nodeInUse reads the policies of another module to refuse the delete; it never
// writes them.
func nodeInUse(ctx context.Context, tx *sql.Tx, id string) error {
	var found int
	err := tx.QueryRowContext(ctx, "SELECT 1 FROM policies WHERE EXISTS(SELECT 1 FROM json_each(policies.scope_json, '$.node_ids') WHERE json_each.value=?)", id).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrNodeInUse
}

func foreignKeyViolation(err error) bool {
	var failure *sqlite.Error
	if errors.As(err, &failure) {
		return failure.Code() == sqliteConstraintForeignKey || failure.Code() == sqliteConstraint
	}
	return strings.Contains(err.Error(), "FOREIGN KEY constraint failed")
}
