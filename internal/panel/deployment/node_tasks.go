package deployment

import (
	"context"
	"database/sql"
)

// CloseNodeTasks closes a deleted node's own single-node work inside the caller's
// transaction, so the node cannot leave a pending operation behind. Multi-node
// batches are never touched: an active batch blocks the deletion instead.
func (r *Repository) CloseNodeTasks(ctx context.Context, tx *sql.Tx, nodeID string) error {
	var active int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM agent_system_update_tasks WHERE node_id=? AND (status IN ('queued','running','unconfirmed') OR (status='failed' AND json_extract(result_json,'$.recovery.attempted')=1 AND json_extract(result_json,'$.recovery.success') IS NOT 1))", nodeID).Scan(&active); err != nil {
		return err
	}
	if active != 0 {
		return ErrNodeBusy
	}
	revisions, err := pendingTargetRevisions(ctx, tx, nodeID)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE deployment_targets SET status='failed',result_code='node_deleted',updated_at=? WHERE node_id=? AND status='pending'", now(), nodeID); err != nil {
		return err
	}
	// The single-node failure path marks the revision of a failed target; a
	// revision this node was the last pending target of ends the same way.
	for _, revision := range revisions {
		if _, err := tx.ExecContext(ctx, "UPDATE config_revisions SET status='failed' WHERE id=? AND status='pending' AND NOT EXISTS(SELECT 1 FROM deployment_targets WHERE revision=? AND status='pending')", revision, revision); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE deployment_commands SET status='failed',result_code='node_deleted' WHERE node_id=? AND status='pending'", nodeID); err != nil {
		return err
	}
	// Core updates have a cleared state: the Owner no longer tracks them.
	if _, err := tx.ExecContext(ctx, "UPDATE core_update_tasks SET status='cleared',updated_at=? WHERE node_id=? AND status IN ('queued','running','failed_closed')", now(), nodeID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE core_remove_tasks SET status='unconfirmed',updated_at=? WHERE node_id=? AND status IN ('queued','running')", now(), nodeID); err != nil {
		return err
	}
	if err := closeAgentUpdateTasks(ctx, tx, nodeID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE node_health_checks SET status='expired' WHERE node_id=? AND status='queued'", nodeID)
	return err
}

func pendingTargetRevisions(ctx context.Context, tx *sql.Tx, nodeID string) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, "SELECT revision FROM deployment_targets WHERE node_id=? AND status='pending'", nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	revisions := []int64{}
	for rows.Next() {
		var revision int64
		if err := rows.Scan(&revision); err != nil {
			return nil, err
		}
		revisions = append(revisions, revision)
	}
	return revisions, rows.Err()
}

// An Agent update task has no cleared state, its terminal statuses must carry a
// result only the Agent can produce, and 'failed_closed' would stay counted as a
// pending operation that blocks restore. The active tasks of a deleted node are
// therefore removed with it; completed tasks stay as history.
func closeAgentUpdateTasks(ctx context.Context, tx *sql.Tx, nodeID string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM agent_update_attempts WHERE task_id IN (SELECT id FROM agent_update_tasks WHERE node_id=? AND status IN ('queued','running','failed_closed'))", nodeID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM agent_update_tasks WHERE node_id=? AND status IN ('queued','running','failed_closed')", nodeID)
	return err
}

// EndNodeBatches ends the work a server being deleted still holds in running
// batches: its pending deployment fails with node_deleted and the batch rolls
// the servers that already applied it back, and its pending rollback counts as
// done so the rollback continues with the next server. A server that was
// reinstalled or lost never answers, so without this the batch, and with it the
// server deletion, would wait forever. The rollback of the other servers still
// runs through their Agents; the deletion waits for it. It answers whether any
// batch changed.
func (r *Repository) EndNodeBatches(ctx context.Context, nodeID string) (bool, error) {
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	revisions := []int64{}
	rows, err := tx.QueryContext(ctx, "SELECT i.revision FROM deployment_batch_items i JOIN deployment_batches b ON b.id=i.batch_id JOIN deployment_targets t ON t.revision=i.revision AND t.node_id=i.node_id WHERE i.node_id=? AND i.status='pending' AND b.status='deploying' AND t.status='pending' ORDER BY i.revision", nodeID)
	if err != nil {
		return false, err
	}
	for rows.Next() {
		var revision int64
		if err := rows.Scan(&revision); err != nil {
			rows.Close()
			return false, err
		}
		revisions = append(revisions, revision)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, err
	}
	for _, revision := range revisions {
		if _, err := tx.ExecContext(ctx, "UPDATE deployment_targets SET status='failed',result_code='node_deleted',updated_at=? WHERE revision=? AND node_id=? AND status='pending'", now(), revision, nodeID); err != nil {
			return false, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE config_revisions SET status='failed' WHERE id=?", revision); err != nil {
			return false, err
		}
		if err := r.advanceBatch(ctx, tx, revision, false); err != nil {
			return false, err
		}
	}
	type rollback struct{ batchID, commandID string }
	rollbacks := []rollback{}
	rows, err = tx.QueryContext(ctx, "SELECT i.batch_id,i.rollback_command_id FROM deployment_batch_items i JOIN deployment_batches b ON b.id=i.batch_id JOIN deployment_commands c ON c.id=i.rollback_command_id WHERE i.node_id=? AND i.status='rollback_pending' AND b.status='rolling_back' AND c.status='pending'", nodeID)
	if err != nil {
		return false, err
	}
	for rows.Next() {
		var item rollback
		if err := rows.Scan(&item.batchID, &item.commandID); err != nil {
			rows.Close()
			return false, err
		}
		rollbacks = append(rollbacks, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, err
	}
	for _, item := range rollbacks {
		if _, err := tx.ExecContext(ctx, "UPDATE deployment_commands SET status='failed',result_code='node_deleted' WHERE id=? AND status='pending'", item.commandID); err != nil {
			return false, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE deployment_batch_items SET status='rolled_back' WHERE rollback_command_id=?", item.commandID); err != nil {
			return false, err
		}
		if err := r.queueRollback(ctx, tx, item.batchID); err != nil {
			return false, err
		}
	}
	if len(revisions)+len(rollbacks) == 0 {
		return false, nil
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if r.BatchChanged != nil {
		r.BatchChanged()
	}
	return true, nil
}
