package deployment

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"proxycontrol/internal/platform/id"
)

// Operation kinds. Each kind has at most one unfinished job at a time.
const (
	OperationNodePublish     = "node_publish"
	OperationTunnelApply     = "tunnel_apply"
	OperationBaselineUpgrade = "baseline_upgrade"
	OperationCoreInstall     = "core_install"
)

// Step actions.
const (
	stepPublishChanged = "publish_changed"
	stepBaseline       = "baseline"
	stepCoreInstall    = "core_install"
	stepAgentUpdate    = "agent_update"
	stepTunnelPublish  = "tunnel_publish"
)

// OperationActiveError refuses a second unfinished job of the same kind.
type OperationActiveError struct{ JobID string }

func (e *OperationActiveError) Error() string {
	return "已有同类后台操作正在进行"
}

// OperationJob is one multi-step operation the panel runs in the background.
// Result carries kind-specific output, such as a tunnel publication result.
type OperationJob struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	Status    string          `json:"status"`
	Message   string          `json:"message"`
	Result    json.RawMessage `json:"result,omitempty"`
	CreatedBy string          `json:"createdBy"`
	CreatedAt string          `json:"createdAt"`
	UpdatedAt string          `json:"updatedAt"`
	Steps     []OperationStep `json:"steps"`

	input  json.RawMessage
	remote string
}

// OperationStep is one action on one server (tunnel_publish spans several
// servers and has no node).
type OperationStep struct {
	Position    int    `json:"position"`
	NodeID      string `json:"nodeId"`
	NodeName    string `json:"nodeName"`
	Action      string `json:"action"`
	Status      string `json:"status"`
	Revision    int64  `json:"revision,omitempty"`
	BatchID     string `json:"batchId,omitempty"`
	TaskID      string `json:"taskId,omitempty"`
	ResultCode  string `json:"resultCode,omitempty"`
	Message     string `json:"message"`
	SubmittedAt string `json:"submittedAt,omitempty"`
	UpdatedAt   string `json:"updatedAt"`

	input json.RawMessage
}

// submitted reports whether the step already recorded what it submitted.
func (s OperationStep) submitted() bool {
	return s.Revision > 0 || s.BatchID != "" || s.TaskID != ""
}

func stepFinished(status string) bool {
	switch status {
	case "success", "unchanged", "failed", "unconfirmed", "not_submitted":
		return true
	}
	return false
}

// activeJobCondition matches a job that is unfinished or still follows a
// submitted step, such as a canceled job whose current step has not settled.
const activeJobCondition = "(j.status IN ('running','paused') OR EXISTS(SELECT 1 FROM operation_job_steps s WHERE s.job_id=j.id AND s.status IN ('running','waiting')))"

// CreateOperationJob stores a job and its steps unless the same kind already
// has an unfinished job.
func (r *Repository) CreateOperationJob(ctx context.Context, kind, actor, remote string, input any, steps []OperationStep) (OperationJob, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return OperationJob{}, err
	}
	jobID, err := id.New()
	if err != nil {
		return OperationJob{}, err
	}
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return OperationJob{}, err
	}
	defer tx.Rollback()
	var active string
	err = tx.QueryRowContext(ctx, "SELECT id FROM operation_jobs j WHERE kind=? AND "+activeJobCondition+" LIMIT 1", kind).Scan(&active)
	if err == nil {
		return OperationJob{}, &OperationActiveError{JobID: active}
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return OperationJob{}, err
	}
	at := now()
	if _, err = tx.ExecContext(ctx, "INSERT INTO operation_jobs(id,kind,status,input_json,created_by,remote_addr,created_at,updated_at) VALUES(?,?,'running',?,?,?,?,?)", jobID, kind, string(raw), actor, remote, at, at); err != nil {
		return OperationJob{}, err
	}
	for i, step := range steps {
		input := step.input
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO operation_job_steps(job_id,position,node_id,node_name,action,status,input_json,updated_at) VALUES(?,?,?,?,?,'queued',?,?)", jobID, i, step.NodeID, step.NodeName, step.Action, string(input), at); err != nil {
			return OperationJob{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return OperationJob{}, err
	}
	return r.OperationJob(ctx, jobID)
}

// appendOperationSteps adds steps after the existing ones of a running job.
func (r *Repository) appendOperationSteps(ctx context.Context, jobID string, steps []OperationStep) error {
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var next int
	if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(position),-1)+1 FROM operation_job_steps WHERE job_id=?", jobID).Scan(&next); err != nil {
		return err
	}
	at := now()
	for i, step := range steps {
		input := step.input
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO operation_job_steps(job_id,position,node_id,node_name,action,status,input_json,updated_at) VALUES(?,?,?,?,?,'queued',?,?)", jobID, next+i, step.NodeID, step.NodeName, step.Action, string(input), at); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Repository) OperationJob(ctx context.Context, jobID string) (OperationJob, error) {
	job := OperationJob{Steps: []OperationStep{}}
	var result, input string
	err := r.Database.QueryRowContext(ctx, "SELECT id,kind,status,message,result_json,input_json,created_by,remote_addr,created_at,updated_at FROM operation_jobs WHERE id=?", jobID).Scan(&job.ID, &job.Kind, &job.Status, &job.Message, &result, &input, &job.CreatedBy, &job.remote, &job.CreatedAt, &job.UpdatedAt)
	if err != nil {
		return job, err
	}
	if result != "" {
		job.Result = json.RawMessage(result)
	}
	job.input = json.RawMessage(input)
	rows, err := r.Database.QueryContext(ctx, "SELECT position,node_id,node_name,action,status,input_json,revision,batch_id,task_id,result_code,message,submitted_at,updated_at FROM operation_job_steps WHERE job_id=? ORDER BY position", jobID)
	if err != nil {
		return job, err
	}
	defer rows.Close()
	for rows.Next() {
		var step OperationStep
		var stepInput string
		if err := rows.Scan(&step.Position, &step.NodeID, &step.NodeName, &step.Action, &step.Status, &stepInput, &step.Revision, &step.BatchID, &step.TaskID, &step.ResultCode, &step.Message, &step.SubmittedAt, &step.UpdatedAt); err != nil {
			return job, err
		}
		step.input = json.RawMessage(stepInput)
		job.Steps = append(job.Steps, step)
	}
	return job, rows.Err()
}

// CurrentOperationJob answers the unfinished job of a kind, else the newest
// finished one; ok is false when the kind never ran.
func (r *Repository) CurrentOperationJob(ctx context.Context, kind string) (OperationJob, bool, error) {
	var jobID string
	err := r.Database.QueryRowContext(ctx, "SELECT id FROM operation_jobs j WHERE kind=? ORDER BY "+activeJobCondition+" DESC, created_at DESC, id DESC LIMIT 1", kind).Scan(&jobID)
	if errors.Is(err, sql.ErrNoRows) {
		return OperationJob{}, false, nil
	}
	if err != nil {
		return OperationJob{}, false, err
	}
	job, err := r.OperationJob(ctx, jobID)
	return job, err == nil, err
}

// runnableOperationJobs lists the jobs the runner must advance: running jobs
// and jobs whose submitted step has not settled.
func (r *Repository) runnableOperationJobs(ctx context.Context) ([]string, error) {
	rows, err := r.Database.QueryContext(ctx, "SELECT id FROM operation_jobs j WHERE j.status='running' OR EXISTS(SELECT 1 FROM operation_job_steps s WHERE s.job_id=j.id AND s.status IN ('running','waiting')) ORDER BY created_at,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var jobID string
		if err := rows.Scan(&jobID); err != nil {
			return nil, err
		}
		ids = append(ids, jobID)
	}
	return ids, rows.Err()
}

// claimOperationStep moves a queued step to running and stamps the submission
// time. It answers false when the step is no longer queued (canceled).
func (r *Repository) claimOperationStep(ctx context.Context, jobID string, step *OperationStep) (bool, error) {
	at := now()
	res, err := r.Database.ExecContext(ctx, "UPDATE operation_job_steps SET status='running',submitted_at=?,message='',updated_at=? WHERE job_id=? AND position=? AND status='queued'", at, at, jobID, step.Position)
	if err != nil {
		return false, err
	}
	count, err := res.RowsAffected()
	if err != nil || count == 0 {
		return false, err
	}
	step.Status, step.SubmittedAt, step.Message, step.UpdatedAt = "running", at, "", at
	return true, nil
}

// saveOperationStep persists a step's progress.
func (r *Repository) saveOperationStep(ctx context.Context, jobID string, step *OperationStep) error {
	step.UpdatedAt = now()
	input := step.input
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	_, err := r.Database.ExecContext(ctx, "UPDATE operation_job_steps SET status=?,input_json=?,revision=?,batch_id=?,task_id=?,result_code=?,message=?,submitted_at=?,updated_at=? WHERE job_id=? AND position=?", step.Status, string(input), step.Revision, step.BatchID, step.TaskID, step.ResultCode, step.Message, step.SubmittedAt, step.UpdatedAt, jobID, step.Position)
	return err
}

// skipOperationStep marks a queued step as not submitted.
func (r *Repository) skipOperationStep(ctx context.Context, jobID string, position int, message string) error {
	_, err := r.Database.ExecContext(ctx, "UPDATE operation_job_steps SET status='not_submitted',message=?,updated_at=? WHERE job_id=? AND position=? AND status='queued'", message, now(), jobID, position)
	return err
}

// finishOperationJob ends a running job. A canceled job keeps its status; only
// the result and message are recorded.
func (r *Repository) finishOperationJob(ctx context.Context, jobID, status, message string, result any) error {
	raw := ""
	if result != nil {
		data, err := json.Marshal(result)
		if err != nil {
			return err
		}
		raw = string(data)
	}
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := now()
	if _, err = tx.ExecContext(ctx, "UPDATE operation_job_steps SET status='not_submitted',message=CASE WHEN message='' THEN '前面的步骤未完成，本步未执行' ELSE message END,updated_at=? WHERE job_id=? AND status='queued'", at, jobID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE operation_jobs SET status=CASE WHEN status='canceled' THEN status ELSE ? END,message=CASE WHEN status='canceled' THEN message ELSE ? END,result_json=?,updated_at=? WHERE id=?", status, message, raw, at, jobID); err != nil {
		return err
	}
	return tx.Commit()
}

// pauseOperationJob pauses a running node publish job after an unconfirmed
// step; the steps after it are marked not submitted until the Owner resumes.
func (r *Repository) pauseOperationJob(ctx context.Context, jobID string) error {
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := now()
	res, err := tx.ExecContext(ctx, "UPDATE operation_jobs SET status='paused',updated_at=? WHERE id=? AND status='running'", at, jobID)
	if err != nil {
		return err
	}
	if count, err := res.RowsAffected(); err != nil || count == 0 {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE operation_job_steps SET status='not_submitted',message='任务已暂停，本节点未提交',updated_at=? WHERE job_id=? AND status='queued'", at, jobID); err != nil {
		return err
	}
	return tx.Commit()
}

// ErrOperationState refuses a resume or cancel the job's status does not allow.
var ErrOperationState = errors.New("operation job state does not allow this action")

// ResumeOperationJob continues a paused node publish job. Without skipCurrent
// the step that paused the job is followed again from now; with it, that step
// stays unconfirmed and the job continues with the next one.
func (r *Repository) ResumeOperationJob(ctx context.Context, jobID string, skipCurrent bool) error {
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := now()
	res, err := tx.ExecContext(ctx, "UPDATE operation_jobs SET status='running',updated_at=? WHERE id=? AND status='paused'", at, jobID)
	if err != nil {
		return err
	}
	if count, err := res.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		return ErrOperationState
	}
	if !skipCurrent {
		if _, err = tx.ExecContext(ctx, "UPDATE operation_job_steps SET status='waiting',submitted_at=?,message='重新等待服务器确认',updated_at=? WHERE job_id=? AND position=(SELECT max(position) FROM operation_job_steps WHERE job_id=? AND status='unconfirmed')", at, at, jobID, jobID); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE operation_job_steps SET status='queued',message='',updated_at=? WHERE job_id=? AND status='not_submitted'", at, jobID); err != nil {
		return err
	}
	return tx.Commit()
}

// CancelOperationJob stops the steps a job has not submitted yet. A step that
// was submitted is still followed to its result.
func (r *Repository) CancelOperationJob(ctx context.Context, jobID string) error {
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := now()
	res, err := tx.ExecContext(ctx, "UPDATE operation_jobs SET status='canceled',message='已停止，未提交的步骤不再执行',updated_at=? WHERE id=? AND status IN ('running','paused')", at, jobID)
	if err != nil {
		return err
	}
	if count, err := res.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		return ErrOperationState
	}
	if _, err = tx.ExecContext(ctx, "UPDATE operation_job_steps SET status='not_submitted',message='任务已停止，本步未执行',updated_at=? WHERE job_id=? AND status IN ('queued','not_submitted')", at, jobID); err != nil {
		return err
	}
	return tx.Commit()
}

// operationStepInput decodes a step's stored input.
func operationStepInput[T any](step OperationStep) (T, error) {
	var value T
	if len(step.input) == 0 {
		return value, nil
	}
	if err := json.Unmarshal(step.input, &value); err != nil {
		return value, fmt.Errorf("operation step %d input: %w", step.Position, err)
	}
	return value, nil
}

func operationJobInput[T any](job OperationJob) (T, error) {
	var value T
	if err := json.Unmarshal(job.input, &value); err != nil {
		return value, fmt.Errorf("operation job %s input: %w", job.ID, err)
	}
	return value, nil
}

func marshalStepInput(value any) (json.RawMessage, error) {
	raw, err := json.Marshal(value)
	return json.RawMessage(raw), err
}
