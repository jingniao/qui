package deployment

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"proxycontrol/internal/panel/proxy"
	"proxycontrol/internal/panel/subscription/availability"
	"proxycontrol/internal/platform/agentidentity"
	"proxycontrol/internal/platform/id"
	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
)

type Batch struct {
	ID        string      `json:"id"`
	ChainID   string      `json:"chainId"`
	Name      string      `json:"name"`
	Author    string      `json:"author"`
	Status    string      `json:"status"`
	CreatedAt string      `json:"createdAt"`
	Items     []BatchItem `json:"items"`
}
type BatchItem struct {
	Position          int    `json:"position"`
	NodeID            string `json:"nodeId"`
	Revision          int64  `json:"revision"`
	PreviousRevision  int64  `json:"previousRevision"`
	Status            string `json:"status"`
	RollbackCommandID string `json:"rollbackCommandId,omitempty"`
}

func (r *Repository) Current(ctx context.Context, nodeID string) (int64, error) {
	var revision int64
	err := r.Database.QueryRowContext(ctx, "SELECT revision FROM node_runtime_state WHERE node_id=?", nodeID).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return revision, err
}
func (r *Repository) Batch(ctx context.Context, batchID string) (Batch, error) {
	return readBatch(ctx, r.Database, batchID)
}

func readBatch(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, batchID string) (Batch, error) {
	batch := Batch{Items: []BatchItem{}}
	err := q.QueryRowContext(ctx, "SELECT id,chain_id,name,author,status,created_at FROM deployment_batches WHERE id=?", batchID).Scan(&batch.ID, &batch.ChainID, &batch.Name, &batch.Author, &batch.Status, &batch.CreatedAt)
	if err != nil {
		return batch, err
	}
	rows, err := q.QueryContext(ctx, "SELECT position,node_id,revision,previous_revision,status,rollback_command_id FROM deployment_batch_items WHERE batch_id=? ORDER BY position", batchID)
	if err != nil {
		return batch, err
	}
	defer rows.Close()
	for rows.Next() {
		var item BatchItem
		if err := rows.Scan(&item.Position, &item.NodeID, &item.Revision, &item.PreviousRevision, &item.Status, &item.RollbackCommandID); err != nil {
			return batch, err
		}
		batch.Items = append(batch.Items, item)
	}
	return batch, rows.Err()
}
func (r *Repository) Batches(ctx context.Context, page, size int) ([]Batch, int, error) {
	var count int
	if err := r.Database.QueryRowContext(ctx, "SELECT count(*) FROM deployment_batches").Scan(&count); err != nil {
		return nil, 0, err
	}
	rows, err := r.Database.QueryContext(ctx, "SELECT id FROM deployment_batches ORDER BY created_at DESC,id LIMIT ? OFFSET ?", size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, 0, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, 0, err
	}
	batches := []Batch{}
	for _, id := range ids {
		batch, err := r.Batch(ctx, id)
		if err != nil {
			return nil, 0, err
		}
		batches = append(batches, batch)
	}
	return batches, count, nil
}

// CreateBatch stores one draft revision per captured node snapshot, in
// publication order. Each revision keeps the inbound intent that belongs to its
// node (see proxy.NodeSnapshot), exactly like a single-node publication, so an
// automatic quota revision can re-enable an inbound the Owner wants enabled even
// when this batch was the node's last publication.
func (r *Repository) CreateBatch(ctx context.Context, chainID, name, author string, snapshots []proxy.NodeSnapshot) (Batch, error) {
	if len(snapshots) < 2 || len(snapshots) > 64 {
		return Batch{}, errors.New("batch must contain two to 64 dependency node snapshots")
	}
	return r.createBatch(ctx, "", chainID, name, author, snapshots)
}

// An existing ID is a durable tunnel preparation, which also supports one node.
func (r *Repository) createBatch(ctx context.Context, batchID, chainID, name, author string, snapshots []proxy.NodeSnapshot) (Batch, error) {
	existing := batchID != ""
	var err error
	if !existing {
		batchID, err = id.New()
	}
	if err != nil {
		return Batch{}, err
	}
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return Batch{}, err
	}
	defer tx.Rollback()
	if err := r.validateBatchDependencies(ctx, tx, snapshots); err != nil {
		return Batch{}, err
	}
	if existing {
		var prepared bool
		if err := tx.QueryRowContext(ctx, "SELECT status='draft' AND json_extract(tunnel_publication_json,'$.phase')='preparing' AND tunnel_finalized=0 FROM deployment_batches WHERE id=?", batchID).Scan(&prepared); err != nil {
			return Batch{}, err
		}
		if !prepared || len(snapshots) < 1 || len(snapshots) > 64 {
			return Batch{}, errors.New("invalid tunnel batch preparation")
		}
	} else {
		if _, err := tx.ExecContext(ctx, "INSERT INTO deployment_batches(id,chain_id,name,author,status,created_at) VALUES(?,?,?,?,'draft',?)", batchID, chainID, name, author, now()); err != nil {
			return Batch{}, err
		}
	}
	seen := map[string]bool{}
	for position, snapshot := range snapshots {
		state := snapshot.State
		if seen[state.NodeID] {
			return Batch{}, errors.New("duplicate batch node")
		}
		seen[state.NodeID] = true
		var previous int64
		err := tx.QueryRowContext(ctx, "SELECT revision FROM node_runtime_state WHERE node_id=?", state.NodeID).Scan(&previous)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Batch{}, err
		}
		if snapshot.ExpectedPreviousRevision != nil && previous != *snapshot.ExpectedPreviousRevision {
			return Batch{}, fmt.Errorf("%w: %s", ErrPublishedBaselineChanged, state.NodeID)
		}
		intent, err := encodeInboundIntent(snapshot.InboundIntent)
		if err != nil {
			return Batch{}, err
		}
		result, err := tx.ExecContext(ctx, "INSERT INTO config_revisions(author,summary,status,created_at,encrypted_state,inbound_enabled_json) VALUES(?,?,'draft',?,?,?)", author, name, now(), []byte{}, intent)
		if err != nil {
			return Batch{}, err
		}
		revision, err := result.LastInsertId()
		if err != nil {
			return Batch{}, err
		}
		state.Revision = revision
		if err := state.Validate(); err != nil {
			return Batch{}, err
		}
		data, err := json.Marshal(state)
		if err != nil {
			return Batch{}, err
		}
		if len(data) > 2<<20 {
			return Batch{}, fmt.Errorf("节点配置有 %.1f MiB，超过 2 MiB 上限；请减少策略引用的规则集", float64(len(data))/(1<<20))
		}
		sealed, err := r.Vault.Seal(data)
		if err != nil {
			return Batch{}, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE config_revisions SET encrypted_state=? WHERE id=?", sealed, revision); err != nil {
			return Batch{}, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO deployment_batch_items(batch_id,position,node_id,revision,previous_revision,status,expected_previous_revision) VALUES(?,?,?,?,?,'waiting',?)", batchID, position, state.NodeID, revision, previous, snapshot.ExpectedPreviousRevision); err != nil {
			return Batch{}, err
		}
	}
	if existing {
		// A tunnel draft is not startable until ALL retained snapshots and this
		// phase transition commit together. Empty/no-change preparations finish
		// through PublishTunnels without ever becoming startable.
		if _, err := tx.ExecContext(ctx, "UPDATE deployment_batches SET tunnel_publication_json=json_set(tunnel_publication_json,'$.phase','ready') WHERE id=?", batchID); err != nil {
			return Batch{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Batch{}, err
	}
	return r.Batch(ctx, batchID)
}
func (r *Repository) StartBatch(ctx context.Context, batchID string) error {
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Read status AND items under the start transaction; preparation can commit
	// items between HTTP preflight and this operation.
	batch, err := readBatch(ctx, tx, batchID)
	if err != nil {
		return err
	}
	if batch.Status != "draft" {
		if batch.Status == "deploying" || batch.Status == "success" {
			return nil
		}
		return errors.New("batch cannot be redeployed")
	}
	var ready bool
	if err := tx.QueryRowContext(ctx, "SELECT tunnel_publication_json IS NULL OR (json_extract(tunnel_publication_json,'$.phase')='ready' AND tunnel_finalized=0) FROM deployment_batches WHERE id=?", batchID).Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("tunnel batch preparation is not complete")
	}
	if len(batch.Items) == 0 {
		return errors.New("deployment batch has no prepared items")
	}
	stored := make([]proxy.NodeSnapshot, 0, len(batch.Items))
	for _, item := range batch.Items {
		state, err := r.stateInTransaction(ctx, tx, item.Revision)
		if err != nil {
			return err
		}
		stored = append(stored, proxy.NodeSnapshot{State: state})
	}
	// What a later target is running may have changed since the batch was
	// created; check the stored states against it again before anything is queued.
	if err := r.validateBatchDependencies(ctx, tx, stored); err != nil {
		return err
	}
	for i, item := range batch.Items {
		state := stored[i].State
		if err := validateStateCoresTx(ctx, tx, state); err != nil {
			return err
		}
		if err := nodeAvailable(ctx, tx, item.NodeID, batchID); err != nil {
			return err
		}
		var previous int64
		err = tx.QueryRowContext(ctx, "SELECT revision FROM node_runtime_state WHERE node_id=?", item.NodeID).Scan(&previous)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var expected sql.NullInt64
		if err := tx.QueryRowContext(ctx, "SELECT expected_previous_revision FROM deployment_batch_items WHERE batch_id=? AND position=?", batchID, item.Position).Scan(&expected); err != nil {
			return err
		}
		if expected.Valid && expected.Int64 != previous {
			return fmt.Errorf("%w: %s", ErrPublishedBaselineChanged, item.NodeID)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE deployment_batch_items SET previous_revision=? WHERE batch_id=? AND position=?", previous, batchID, item.Position); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE deployment_batches SET status='deploying' WHERE id=?", batchID); err != nil {
		return err
	}
	if err := r.queueItem(ctx, tx, batchID, batch.Items[0]); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if r.Queued != nil {
		r.Queued(batch.Items[0].Revision)
	}
	return nil
}
func (r *Repository) queueItem(ctx context.Context, tx *sql.Tx, batchID string, item BatchItem) error {
	state, err := r.stateInTransaction(ctx, tx, item.Revision)
	if err != nil {
		return err
	}
	if state.NodeID != item.NodeID {
		return errors.New("batch snapshot node mismatch")
	}
	if err := r.relayTargetsInTransaction(ctx, tx, state); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO deployment_targets(revision,node_id,status,updated_at) VALUES(?,?,'pending',?)", item.Revision, item.NodeID, now()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE config_revisions SET status='pending' WHERE id=?", item.Revision); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE deployment_batch_items SET status='pending' WHERE batch_id=? AND position=?", batchID, item.Position)
	return err
}
func (r *Repository) advanceBatch(ctx context.Context, tx *sql.Tx, revision int64, success bool) error {
	var batchID string
	var position int
	err := tx.QueryRowContext(ctx, "SELECT batch_id,position FROM deployment_batch_items WHERE revision=?", revision).Scan(&batchID, &position)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	status := "failed"
	if success {
		status = "success"
	}
	if _, err := tx.ExecContext(ctx, "UPDATE deployment_batch_items SET status=? WHERE batch_id=? AND position=?", status, batchID, position); err != nil {
		return err
	}
	if !success {
		if _, err := tx.ExecContext(ctx, "UPDATE deployment_batches SET status='rolling_back' WHERE id=?", batchID); err != nil {
			return err
		}
		return r.queueRollback(ctx, tx, batchID)
	}
	var next BatchItem
	err = tx.QueryRowContext(ctx, "SELECT position,node_id,revision,previous_revision,status,rollback_command_id FROM deployment_batch_items WHERE batch_id=? AND status='waiting' ORDER BY position LIMIT 1", batchID).Scan(&next.Position, &next.NodeID, &next.Revision, &next.PreviousRevision, &next.Status, &next.RollbackCommandID)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, "UPDATE deployment_batches SET status='success' WHERE id=?", batchID)
		return err
	}
	if err != nil {
		return err
	}
	if err := r.queueItem(ctx, tx, batchID, next); err != nil {
		if !errors.Is(err, ErrDependency) {
			return err
		}
		// Persist the previous node's successful receipt even if the next hop
		// cannot be queued. Returning the error would undo that receipt forever.
		if _, updateErr := tx.ExecContext(ctx, "UPDATE deployment_batch_items SET status='failed' WHERE batch_id=? AND position=?", batchID, next.Position); updateErr != nil {
			return updateErr
		}
		if _, updateErr := tx.ExecContext(ctx, "UPDATE config_revisions SET status='failed' WHERE id=?", next.Revision); updateErr != nil {
			return updateErr
		}
		if _, updateErr := tx.ExecContext(ctx, "INSERT INTO deployment_targets(revision,node_id,status,result_code,updated_at) VALUES(?,?,'failed','dependency_not_ready',?)", next.Revision, next.NodeID, now()); updateErr != nil {
			return updateErr
		}
		if _, updateErr := tx.ExecContext(ctx, "UPDATE deployment_batches SET status='rolling_back' WHERE id=?", batchID); updateErr != nil {
			return updateErr
		}
		return r.queueRollback(ctx, tx, batchID)
	}
	return nil
}

// queueRollback reverts the last successful item. A deleted server is skipped:
// it runs nothing the panel tracks, and a server can be deleted while a batch
// it took part in is waiting for a manual rollback.
func (r *Repository) queueRollback(ctx context.Context, tx *sql.Tx, batchID string) error {
	var item BatchItem
	err := tx.QueryRowContext(ctx, "SELECT i.position,i.node_id,i.revision,i.previous_revision FROM deployment_batch_items i JOIN nodes n ON n.id=i.node_id WHERE i.batch_id=? AND i.status='success' AND n.deleted_at IS NULL ORDER BY i.position DESC LIMIT 1", batchID).Scan(&item.Position, &item.NodeID, &item.Revision, &item.PreviousRevision)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, "UPDATE deployment_batches SET status='rolled_back' WHERE id=?", batchID)
		return err
	}
	if err != nil {
		return err
	}
	commandID, err := id.New()
	if err != nil {
		return err
	}
	proposed := desiredstate.State{NodeID: item.NodeID}
	if item.PreviousRevision != 0 {
		proposed, err = r.stateInTransaction(ctx, tx, item.PreviousRevision)
		if err != nil {
			return err
		}
	}
	commandStatus, itemStatus, resultCode := "pending", "rollback_pending", ""
	if err := r.keepReferencedServerEgressListener(ctx, tx, proposed); errors.Is(err, ErrDependency) {
		// Preserve the preceding Agent acknowledgement while recording that
		// this node's rollback cannot be dispatched safely.
		commandStatus, itemStatus, resultCode = "failed", "rollback_failed", "dependency_not_ready"
		if _, err := tx.ExecContext(ctx, "UPDATE deployment_batches SET status='rollback_failed' WHERE id=?", batchID); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO deployment_commands(id,node_id,revision,operation,status,result_code,created_at) VALUES(?,?,?,'rollback',?,?,?)", commandID, item.NodeID, item.PreviousRevision, commandStatus, resultCode, now()); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE deployment_batch_items SET status=?,rollback_command_id=? WHERE batch_id=? AND position=?", itemStatus, commandID, batchID, item.Position)
	return err
}
func (r *Repository) RollbackBatch(ctx context.Context, batchID string) error {
	batch, err := r.Batch(ctx, batchID)
	if err != nil {
		return err
	}
	if batch.Status == "rolled_back" || batch.Status == "rolling_back" {
		return nil
	}
	if batch.Status != "success" && batch.Status != "rollback_failed" {
		return errors.New("only a completed batch can be manually rolled back")
	}
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var currentStatus string
	if err := tx.QueryRowContext(ctx, "SELECT status FROM deployment_batches WHERE id=?", batchID).Scan(&currentStatus); err != nil {
		return err
	}
	if currentStatus == "rolled_back" || currentStatus == "rolling_back" {
		return nil
	}
	if currentStatus != "success" && currentStatus != "rollback_failed" {
		return errors.New("batch cannot be rolled back")
	}
	for _, item := range batch.Items {
		var deleted bool
		if err := tx.QueryRowContext(ctx, "SELECT deleted_at IS NOT NULL FROM nodes WHERE id=?", item.NodeID).Scan(&deleted); err != nil {
			return err
		}
		if deleted {
			continue
		}
		if err := nodeAvailable(ctx, tx, item.NodeID, batchID); err != nil {
			return err
		}
		if item.Status == "success" || item.Status == "rollback_failed" {
			var current int64
			if err := tx.QueryRowContext(ctx, "SELECT revision FROM node_runtime_state WHERE node_id=?", item.NodeID).Scan(&current); err != nil {
				return err
			}
			if current != item.Revision {
				return errors.New("batch node has changed since deployment; rollback would overwrite a newer configuration")
			}
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE deployment_batch_items SET status='success' WHERE batch_id=? AND status='rollback_failed'", batchID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE deployment_batches SET status='rolling_back' WHERE id=?", batchID); err != nil {
		return err
	}
	if err := r.queueRollback(ctx, tx, batchID); err != nil {
		return err
	}
	return tx.Commit()
}
func (r *Repository) PendingRollback(ctx context.Context, nodeID string) (*pb.RollbackCommand, error) {
	command := &pb.RollbackCommand{}
	err := r.Database.QueryRowContext(ctx, "SELECT id,revision,EXISTS(SELECT 1 FROM node_restart_requests r WHERE r.command_id=deployment_commands.id),coalesce((SELECT core FROM node_restart_requests r WHERE r.command_id=deployment_commands.id),'') FROM deployment_commands WHERE node_id=? AND status='pending' ORDER BY created_at,id LIMIT 1", nodeID).Scan(&command.CommandId, &command.Revision, &command.RestartCurrent, &command.Core)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil && command.Revision > 0 {
		if _, readErr := r.State(ctx, command.Revision); readErr != nil {
			return nil, readErr
		}
	}
	return command, err
}
func (r *Repository) CommandResult(ctx context.Context, nodeID string, result *pb.ApplyResult) error {
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := agentidentity.CheckTx(ctx, tx, nodeID); err != nil {
		return err
	}
	var owner, previous string
	var revision int64
	if err := tx.QueryRowContext(ctx, "SELECT node_id,revision,status FROM deployment_commands WHERE id=?", result.CommandId).Scan(&owner, &revision, &previous); err != nil {
		return err
	}
	var core string
	err = tx.QueryRowContext(ctx, "SELECT core FROM node_restart_requests WHERE command_id=?", result.CommandId).Scan(&core)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if owner != nodeID || revision != result.Revision || core != result.Core {
		return errors.New("rollback command result mismatch")
	}
	status := "failed"
	if result.Success {
		status = "success"
	}
	if previous != "pending" {
		if previous == status {
			return nil
		}
		return errors.New("conflicting rollback result")
	}
	if _, err := tx.ExecContext(ctx, "UPDATE deployment_commands SET status=?,result_code=? WHERE id=?", status, result.Code, result.CommandId); err != nil {
		return err
	}
	if result.Success {
		if revision == 0 {
			if _, err := tx.ExecContext(ctx, "DELETE FROM node_runtime_state WHERE node_id=?", nodeID); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, "INSERT INTO node_runtime_state(node_id,revision) VALUES(?,?) ON CONFLICT(node_id) DO UPDATE SET revision=excluded.revision", nodeID, revision); err != nil {
				return err
			}
		}
	}
	if result.Success {
		if err := availability.CaptureNodeTx(ctx, tx, r.Vault, nodeID); err != nil {
			return err
		}
	}
	var batchID string
	err = tx.QueryRowContext(ctx, "SELECT batch_id FROM deployment_batch_items WHERE rollback_command_id=?", result.CommandId).Scan(&batchID)
	if err == nil {
		itemStatus := "rollback_failed"
		if result.Success {
			itemStatus = "rolled_back"
		}
		if _, err := tx.ExecContext(ctx, "UPDATE deployment_batch_items SET status=? WHERE rollback_command_id=?", itemStatus, result.CommandId); err != nil {
			return err
		}
		if !result.Success {
			if _, err := tx.ExecContext(ctx, "UPDATE deployment_batches SET status='rollback_failed' WHERE id=?", batchID); err != nil {
				return err
			}
		} else if err := r.queueRollback(ctx, tx, batchID); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if r.BatchChanged != nil {
		r.BatchChanged()
	}
	if result.Success {
		r.notifyApplied(nodeID, "post-rollback")
	}
	return nil
}
