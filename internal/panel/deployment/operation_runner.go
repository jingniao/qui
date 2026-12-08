package deployment

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"proxycontrol/internal/panel/node"
	"proxycontrol/internal/panel/proxy"
	"proxycontrol/pkg/contracts/desiredstate"
	"proxycontrol/pkg/contracts/release"
)

// How long a submitted step is followed before it counts as unconfirmed. The
// baseline and core install limits are the ones the browser used before.
const (
	publishStepWait = 10 * time.Minute
	baselineWait    = 3 * time.Minute
	coreInstallWait = 5 * time.Minute
	tunnelStepWait  = 10 * time.Minute
)

// TunnelOperations is the tunnel planning and publication the runner drives.
type TunnelOperations interface {
	PlanTunnels(context.Context, proxy.PublishSelection) (proxy.PublishPlan, error)
	StartTunnelPublication(context.Context, proxy.PublishSelection, string, proxy.AccessReader) (proxy.TunnelStart, error)
	TunnelPublicationOutcome(context.Context, proxy.TunnelStart) (proxy.PublishResult, bool, error)
}

// OperationRunner advances operation jobs in the background. Each runnable job
// is followed by its own goroutine; all progress lives in the database, so a
// panel restart continues where it stopped without submitting a step twice.
type OperationRunner struct {
	Repository *Repository
	// Deployments publishes nodes and baselines exactly like the HTTP API.
	Deployments *Handler
	CoreAudit   ReleaseAccess
	Catalogue   ReleaseAccess
	// Releases answers the qui Nginx release; nil uses the shared default.
	Releases *CoreReleaseService
	Tunnels  TunnelOperations
	Users    proxy.AccessReader
	Logger   *slog.Logger
	// PollInterval defaults to three seconds.
	PollInterval time.Duration

	once    sync.Once
	wake    chan struct{}
	mu      sync.Mutex
	running map[string]bool
}

func (o *OperationRunner) init() {
	o.once.Do(func() {
		o.wake = make(chan struct{}, 1)
		o.running = map[string]bool{}
	})
}

// Wake makes the runner look for new or resumed jobs now.
func (o *OperationRunner) Wake() {
	o.init()
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

func (o *OperationRunner) poll() time.Duration {
	if o.PollInterval > 0 {
		return o.PollInterval
	}
	return 3 * time.Second
}

// Run follows runnable jobs until ctx ends and waits for their goroutines.
func (o *OperationRunner) Run(ctx context.Context) {
	o.init()
	var jobs sync.WaitGroup
	defer jobs.Wait()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		ids, err := o.Repository.runnableOperationJobs(ctx)
		if err != nil && ctx.Err() == nil {
			o.Logger.Error("operation jobs unavailable", "error", err)
		}
		for _, jobID := range ids {
			o.mu.Lock()
			busy := o.running[jobID]
			o.running[jobID] = true
			o.mu.Unlock()
			if busy {
				continue
			}
			jobs.Add(1)
			go func(jobID string) {
				defer jobs.Done()
				defer func() {
					o.mu.Lock()
					delete(o.running, jobID)
					o.mu.Unlock()
				}()
				if err := o.runJob(ctx, jobID); err != nil && ctx.Err() == nil {
					// The job keeps its persisted state; the next scan retries it.
					o.Logger.Error("operation job stopped", "job", jobID, "error", err)
				}
			}(jobID)
		}
		select {
		case <-ctx.Done():
			return
		case <-o.wake:
		case <-ticker.C:
		}
	}
}

func (o *OperationRunner) runJob(ctx context.Context, jobID string) error {
	job, err := o.Repository.OperationJob(ctx, jobID)
	if err != nil {
		return err
	}
	switch job.Kind {
	case OperationNodePublish:
		return o.runNodePublish(ctx, job)
	case OperationTunnelApply:
		return o.runTunnelApply(ctx, job)
	case OperationBaselineUpgrade:
		return o.runBaselineUpgrade(ctx, job)
	case OperationCoreInstall:
		return o.runCoreInstall(ctx, job)
	}
	return fmt.Errorf("unknown operation kind %q", job.Kind)
}

// nextStep answers the step to work on: a submitted step first, then the first
// queued one. ok is false when nothing is left.
func nextStep(job OperationJob) (OperationStep, bool) {
	for _, step := range job.Steps {
		if step.Status == "running" || step.Status == "waiting" {
			return step, true
		}
	}
	for _, step := range job.Steps {
		if step.Status == "queued" {
			return step, true
		}
	}
	return OperationStep{}, false
}

// --- node policy publication ---

type nodePublishInput struct {
	Summary string   `json:"summary"`
	NodeIDs []string `json:"nodeIds"`
}

// runNodePublish publishes one node at a time: a batch of one node may reserve
// the next selected server until it ends. A failure continues with the next
// node; an unconfirmed node pauses the job.
func (o *OperationRunner) runNodePublish(ctx context.Context, job OperationJob) error {
	for {
		job, err := o.Repository.OperationJob(ctx, job.ID)
		if err != nil {
			return err
		}
		if job.Status == "paused" {
			return nil
		}
		step, ok := nextStep(job)
		if !ok {
			status := "succeeded"
			for _, s := range job.Steps {
				if s.Status != "success" && s.Status != "unchanged" {
					status = "finished_with_errors"
				}
			}
			return o.Repository.finishOperationJob(ctx, job.ID, status, "", nil)
		}
		if err := o.runStep(ctx, job, &step); err != nil {
			return err
		}
		if step.Status == "unconfirmed" {
			if err := o.Repository.pauseOperationJob(ctx, job.ID); err != nil {
				return err
			}
		}
	}
}

// --- tunnel application ---

type tunnelApplyInput struct {
	Selection proxy.PublishSelection `json:"selection"`
}

// tunnelPublishStepInput keeps the started publication, so the outcome can be
// read again after a restart. Servers is filled from the plan when the job is
// created and replaced by the started publication's own list.
type tunnelPublishStepInput struct {
	Start   proxy.TunnelStart `json:"start"`
	Retried bool              `json:"retried"`
}

// tunnelApplyResult is the job result the tunnel pages render.
type tunnelApplyResult struct {
	Publish *proxy.PublishResult `json:"publish,omitempty"`
	Error   *operationError      `json:"error,omitempty"`
}

type operationError struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

func describeOperationError(err error) *operationError {
	if _, code, message, details, ok := proxy.TunnelFailure(err); ok {
		return &operationError{Code: code, Message: message, Details: details}
	}
	var failure *apiFailure
	if errors.As(err, &failure) {
		return &operationError{Code: failure.Code, Message: failure.Message, Details: failure.Details}
	}
	var capability *node.CapabilityError
	if errors.As(err, &capability) {
		return &operationError{Code: capability.Code(), Message: capability.Message}
	}
	return &operationError{Code: "operation_failed", Message: err.Error()}
}

// runTunnelApply installs GOST where the plan asked for it, then publishes the
// selection once. Every server's installation is attempted; the tunnels are
// published only when all succeeded, and installed cores stay.
func (o *OperationRunner) runTunnelApply(ctx context.Context, job OperationJob) error {
	for {
		job, err := o.Repository.OperationJob(ctx, job.ID)
		if err != nil {
			return err
		}
		step, ok := nextStep(job)
		if !ok {
			return o.settleTunnelApply(ctx, job)
		}
		if step.Action == stepTunnelPublish && step.Status == "queued" {
			if failures := installFailures(job, step.Position); len(failures) > 0 {
				message := "GOST 安装未全部成功，未应用到服务器；已安装的核心保留。" + strings.Join(failures, "；")
				return o.Repository.finishOperationJob(ctx, job.ID, "failed", message, nil)
			}
		}
		if step.Status == "queued" && step.Action == stepCoreInstall && previousStepFailed(job, step) {
			if err := o.Repository.skipOperationStep(ctx, job.ID, step.Position, "基础配置未完成，未安装"); err != nil {
				return err
			}
			continue
		}
		if err := o.runStep(ctx, job, &step); err != nil {
			return err
		}
		if step.Action == stepTunnelPublish && step.Status == "not_submitted" && step.ResultCode == "gost_install_required" {
			if done, err := o.retryTunnelInstall(ctx, job); err != nil || done {
				return err
			}
		}
	}
}

// installFailures lists the failed steps before a tunnel publish step.
func installFailures(job OperationJob, before int) []string {
	failures := []string{}
	for _, s := range job.Steps {
		if s.Position >= before {
			break
		}
		if s.Action == stepTunnelPublish {
			continue
		}
		if s.Status == "failed" || s.Status == "unconfirmed" || s.Status == "not_submitted" {
			failures = append(failures, s.NodeName+"："+s.Message)
		}
	}
	return failures
}

// previousStepFailed reports whether the step before this one on the same node
// did not succeed, such as a baseline that failed before a core installation.
func previousStepFailed(job OperationJob, step OperationStep) bool {
	for i := len(job.Steps) - 1; i >= 0; i-- {
		s := job.Steps[i]
		if s.Position >= step.Position || s.NodeID != step.NodeID {
			continue
		}
		return s.Status != "success"
	}
	return false
}

// retryTunnelInstall plans again after a server lost GOST between the check and
// the start, and appends one more round of installation and publication. It
// answers true when the job ended instead.
func (o *OperationRunner) retryTunnelInstall(ctx context.Context, job OperationJob) (bool, error) {
	input, err := operationJobInput[tunnelApplyInput](job)
	if err != nil {
		return true, err
	}
	plan, err := o.Tunnels.PlanTunnels(ctx, input.Selection)
	if err != nil {
		return true, o.Repository.finishOperationJob(ctx, job.ID, "failed", err.Error(), tunnelApplyResult{Error: describeOperationError(err)})
	}
	if !plan.OK || len(plan.Conflicts) > 0 {
		return true, o.Repository.finishOperationJob(ctx, job.ID, "failed", tunnelPlanProblem(plan), nil)
	}
	steps, err := o.Deployments.tunnelSteps(ctx, plan, true)
	if err != nil {
		return true, err
	}
	return false, o.Repository.appendOperationSteps(ctx, job.ID, steps)
}

// settleTunnelApply ends the job from its last tunnel publish step. A canceled
// job that never published keeps its canceled state.
func (o *OperationRunner) settleTunnelApply(ctx context.Context, job OperationJob) error {
	var step *OperationStep
	for i := range job.Steps {
		if job.Steps[i].Action == stepTunnelPublish {
			step = &job.Steps[i]
		}
	}
	if step == nil || step.Status == "not_submitted" {
		message := "未下发"
		if step != nil {
			message = step.Message
		}
		return o.Repository.finishOperationJob(ctx, job.ID, "failed", message, nil)
	}
	result := tunnelApplyResult{}
	status := "failed"
	published, ok, err := tunnelOutcome(*step)
	switch {
	case err != nil:
		return err
	case ok:
		result.Publish = &published
		if published.Status == "success" {
			status = "succeeded"
		}
	case step.Status == "unconfirmed":
		status = "finished_with_errors"
	default:
		result.Error = &operationError{Code: step.ResultCode, Message: step.Message}
	}
	return o.Repository.finishOperationJob(ctx, job.ID, status, step.Message, result)
}

// tunnelOutcome reads the stored publication result of a finished step.
func tunnelOutcome(step OperationStep) (proxy.PublishResult, bool, error) {
	var stored struct {
		Result *proxy.PublishResult `json:"result"`
	}
	if len(step.input) == 0 {
		return proxy.PublishResult{}, false, nil
	}
	if err := json.Unmarshal(step.input, &stored); err != nil {
		return proxy.PublishResult{}, false, err
	}
	if stored.Result == nil {
		return proxy.PublishResult{}, false, nil
	}
	return *stored.Result, true, nil
}

func tunnelPlanProblem(plan proxy.PublishPlan) string {
	parts := []string{plan.Message}
	if plan.Message == "" {
		parts[0] = "配置检查未通过"
	}
	names := map[string]string{}
	for _, s := range plan.Servers {
		names[s.NodeID] = s.NodeName
	}
	for _, c := range plan.Conflicts {
		name := names[c.NodeID]
		if name == "" {
			name = c.NodeID
		}
		parts = append(parts, fmt.Sprintf("%s:%d 已被 %s 占用", name, c.Port, c.UsedBy))
	}
	return strings.Join(parts, "；")
}

// --- baseline before an upgrade ---

type coreInstallStepInput struct {
	Component string `json:"component"`
	Version   string `json:"version"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	// Wait follows the installation until the node reports the core; without
	// it the step ends once the task is queued, as the version page tracks it.
	Wait bool `json:"wait"`
}

type agentUpdateStepInput struct {
	Version string `json:"version"`
}

// runBaselineUpgrade follows each server on its own: the baseline, then the
// queued upgrade. Servers do not depend on each other.
func (o *OperationRunner) runBaselineUpgrade(ctx context.Context, job OperationJob) error {
	nodes := []string{}
	seen := map[string]bool{}
	for _, s := range job.Steps {
		if !seen[s.NodeID] {
			seen[s.NodeID] = true
			nodes = append(nodes, s.NodeID)
		}
	}
	var wg sync.WaitGroup
	errs := make([]error, len(nodes))
	for i, nodeID := range nodes {
		wg.Add(1)
		go func(i int, nodeID string) {
			defer wg.Done()
			errs[i] = o.runNodeSteps(ctx, job.ID, nodeID)
		}(i, nodeID)
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	job, err := o.Repository.OperationJob(ctx, job.ID)
	if err != nil {
		return err
	}
	status := "succeeded"
	for _, s := range job.Steps {
		if s.Status != "success" {
			status = "finished_with_errors"
		}
	}
	return o.Repository.finishOperationJob(ctx, job.ID, status, "", nil)
}

// runNodeSteps runs one server's steps in order; a step that did not succeed
// leaves the server's later steps unsubmitted.
func (o *OperationRunner) runNodeSteps(ctx context.Context, jobID, nodeID string) error {
	for {
		job, err := o.Repository.OperationJob(ctx, jobID)
		if err != nil {
			return err
		}
		var step OperationStep
		found := false
		for _, s := range job.Steps {
			if s.NodeID == nodeID && !stepFinished(s.Status) {
				step, found = s, true
				break
			}
		}
		if !found {
			return nil
		}
		if step.Status == "queued" && previousStepFailed(job, step) {
			if err := o.Repository.skipOperationStep(ctx, jobID, step.Position, "基础配置未完成，未排队"); err != nil {
				return err
			}
			continue
		}
		if err := o.runStep(ctx, job, &step); err != nil {
			return err
		}
	}
}

// --- Nginx guard installation ---

// runCoreInstall runs the baseline (when needed) and the installation in order.
func (o *OperationRunner) runCoreInstall(ctx context.Context, job OperationJob) error {
	for {
		job, err := o.Repository.OperationJob(ctx, job.ID)
		if err != nil {
			return err
		}
		step, ok := nextStep(job)
		if !ok {
			status, message := "succeeded", ""
			for _, s := range job.Steps {
				if s.Status != "success" {
					status, message = "failed", s.Message
					break
				}
			}
			return o.Repository.finishOperationJob(ctx, job.ID, status, message, nil)
		}
		if step.Status == "queued" && previousStepFailed(job, step) {
			if err := o.Repository.skipOperationStep(ctx, job.ID, step.Position, "基础配置未完成，未安装"); err != nil {
				return err
			}
			continue
		}
		if err := o.runStep(ctx, job, &step); err != nil {
			return err
		}
	}
}

// --- steps ---

// runStep takes a step from queued (or interrupted) to a finished or waiting
// state and follows a waiting step until it settles or times out. It returns
// only database and context errors; step failures are recorded on the step.
func (o *OperationRunner) runStep(ctx context.Context, job OperationJob, step *OperationStep) error {
	switch {
	case step.Status == "queued":
		claimed, err := o.Repository.claimOperationStep(ctx, job.ID, step)
		if err != nil || !claimed {
			return err
		}
		if err := o.submit(ctx, job, step); err != nil {
			return err
		}
	case step.Status == "running" && step.submitted():
		step.Status = "waiting"
	case step.Status == "running":
		// The panel stopped between the submission and its record.
		adopted, err := o.adopt(ctx, job, step)
		if err != nil {
			return err
		}
		if !adopted {
			if err := o.submit(ctx, job, step); err != nil {
				return err
			}
		} else if err := o.Repository.saveOperationStep(ctx, job.ID, step); err != nil {
			return err
		}
	}
	if step.Status != "waiting" {
		return nil
	}
	return o.wait(ctx, job, step)
}

func (o *OperationRunner) submit(ctx context.Context, job OperationJob, step *OperationStep) error {
	switch step.Action {
	case stepPublishChanged:
		input, err := operationJobInput[nodePublishInput](job)
		if err != nil {
			return err
		}
		publication, err := o.Deployments.publishOne(ctx, step.NodeID, input.Summary, job.CreatedBy, job.remote, true)
		switch {
		case err != nil:
			step.Status, step.ResultCode = "failed", describeOperationError(err).Code
			step.Message = "发布未提交：" + err.Error()
		case publication.Unchanged:
			step.Status, step.Message = "unchanged", "配置已是最新"
		default:
			step.Status, step.Revision, step.BatchID = "waiting", publication.Revision, publication.BatchID
			step.Message = fmt.Sprintf("配置 #%d 已提交，等待服务器确认", publication.Revision)
		}
	case stepBaseline:
		revision, err := o.Deployments.baselineOne(ctx, step.NodeID, job.CreatedBy, job.remote)
		var failure *apiFailure
		switch {
		case errors.As(err, &failure) && failure.Code == "baseline_not_needed":
			step.Status, step.Message = "success", "已有确认的配置，无需基础配置"
		case err != nil:
			step.Status, step.ResultCode = "failed", describeOperationError(err).Code
			step.Message = "基础配置未发布：" + err.Error()
		default:
			step.Status, step.Revision = "waiting", revision
			step.Message = fmt.Sprintf("基础配置 #%d 已提交，等待服务器确认", revision)
		}
	case stepCoreInstall:
		if err := o.submitCoreInstall(ctx, job, step); err != nil {
			return err
		}
	case stepAgentUpdate:
		input, err := operationStepInput[agentUpdateStepInput](*step)
		if err != nil {
			return err
		}
		revision, err := o.Repository.Current(ctx, step.NodeID)
		if err != nil {
			return err
		}
		task, err := o.Repository.QueueAgentSystemUpdate(ctx, o.Catalogue, step.NodeID, input.Version, job.CreatedBy, job.remote, revision)
		if err != nil {
			step.Status, step.Message = "failed", "Agent 升级未排队："+err.Error()
		} else {
			step.Status, step.TaskID = "success", task.ID
			step.Message = "已排队升级 Agent 到 v" + input.Version
		}
	case stepTunnelPublish:
		if err := o.submitTunnelPublish(ctx, job, step); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown operation step %q", step.Action)
	}
	return o.Repository.saveOperationStep(ctx, job.ID, step)
}

func (o *OperationRunner) submitCoreInstall(ctx context.Context, job OperationJob, step *OperationStep) error {
	input, err := operationStepInput[coreInstallStepInput](*step)
	if err != nil {
		return err
	}
	n, err := o.Repository.nodeForOperation(ctx, o.Deployments.Nodes, step.NodeID)
	if errors.Is(err, errNodeDeleted) || errors.Is(err, errNodeDisabled) {
		step.Status, step.Message = "failed", err.Error()
		return nil
	}
	if err != nil {
		return err
	}
	if input.Wait && node.SelectedCore(n.Capabilities, input.Component) != nil {
		step.Status, step.Message = "success", coreLabel(input.Component)+" 已安装"
		return nil
	}
	if input.URL == "" {
		fields, err := o.pinnedCoreRelease(ctx, n, input.Component)
		if err != nil {
			step.Status, step.Message = "failed", err.Error()
			return nil
		}
		input.Version, input.URL, input.SHA256 = fields.Version, fields.URL, fields.SHA256
		if step.input, err = marshalStepInput(input); err != nil {
			return err
		}
	}
	revision, err := o.Repository.Current(ctx, step.NodeID)
	if err != nil {
		return err
	}
	task, err := o.Repository.QueueCoreUpdate(ctx, o.CoreAudit, step.NodeID, job.CreatedBy, job.remote, revision, CoreUpdateInput{Component: input.Component, Version: input.Version, URL: input.URL, SHA256: input.SHA256})
	if err != nil {
		step.Status, step.Message = "failed", coreLabel(input.Component)+" 安装任务未排队："+err.Error()
		return nil
	}
	step.TaskID = task.ID
	if !input.Wait {
		step.Status, step.Message = "success", fmt.Sprintf("已排队 %s v%s", coreLabel(input.Component), input.Version)
		return nil
	}
	step.Status, step.Message = "waiting", "正在安装 "+coreLabel(input.Component)
	return nil
}

func coreLabel(component string) string {
	switch component {
	case desiredstate.CoreGost:
		return "GOST"
	case desiredstate.CoreNginx:
		return "Nginx"
	}
	return component
}

var (
	errNodeDeleted  = errors.New("服务器已删除")
	errNodeDisabled = errors.New("服务器已停用")
)

// nodeForOperation reads a node a step acts on; a deleted or disabled node is
// reported as the step's failure.
func (r *Repository) nodeForOperation(ctx context.Context, nodes *node.Repository, nodeID string) (node.Node, error) {
	n, err := nodes.Get(ctx, nodeID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && n.DeletedAt != "" {
		return n, errNodeDeleted
	}
	if err != nil {
		return n, err
	}
	if !n.Enabled {
		return n, errNodeDisabled
	}
	return n, nil
}

type coreReleaseFields struct{ Version, URL, SHA256 string }

// pinnedCoreRelease answers the archive the panel installs for GOST (the
// reviewed pin) and the qui Nginx guard (this panel's Nginx build from the
// newest qui release that carries it), for the node's own architecture.
func (o *OperationRunner) pinnedCoreRelease(ctx context.Context, n node.Node, component string) (coreReleaseFields, error) {
	parts := strings.Split(n.OS, "/")
	arch := ""
	if len(parts) == 2 {
		arch = parts[1]
	}
	switch component {
	case desiredstate.CoreGost:
		if arch != "amd64" {
			return coreReleaseFields{}, errors.New("没有适用于该服务器的 GOST 资产或摘要")
		}
		return coreReleaseFields{Version: release.GostVersion, URL: "https://github.com/go-gost/gost/releases/download/" + release.GostTag + "/" + release.GostAsset, SHA256: release.GostArchiveSHA256}, nil
	case desiredstate.CoreNginx:
		service := o.Releases
		if service == nil {
			service = defaultCoreReleases
		}
		list, err := service.List(ctx, "nginx", "qui", false)
		if err != nil {
			return coreReleaseFields{}, fmt.Errorf("无法读取 Nginx 发布信息：%w", err)
		}
		for _, item := range list.Items {
			if item.Version != release.QuiNginxVersion {
				continue
			}
			for _, asset := range item.Assets {
				if asset.Platform == "linux/"+arch && asset.Libc == "" && asset.URL != "" && asset.SHA256 != "" {
					return coreReleaseFields{Version: item.Version, URL: asset.URL, SHA256: asset.SHA256}, nil
				}
			}
		}
		return coreReleaseFields{}, fmt.Errorf("没有适用于该服务器的 Nginx %s 发布资产或摘要", release.QuiNginxVersion)
	}
	return coreReleaseFields{}, fmt.Errorf("不支持自动安装 %s", component)
}

func (o *OperationRunner) submitTunnelPublish(ctx context.Context, job OperationJob, step *OperationStep) error {
	input, err := operationJobInput[tunnelApplyInput](job)
	if err != nil {
		return err
	}
	stored, err := operationStepInput[tunnelPublishStepInput](*step)
	if err != nil {
		return err
	}
	start, err := o.Tunnels.StartTunnelPublication(ctx, input.Selection, job.CreatedBy, o.Users)
	if err != nil {
		described := describeOperationError(err)
		if described.Code == "gost_install_required" && !stored.Retried {
			step.Status, step.ResultCode = "not_submitted", described.Code
			step.Message = "检查后有服务器缺少 GOST，补装后重新下发"
			return nil
		}
		step.Status, step.ResultCode, step.Message = "failed", described.Code, described.Message
		return nil
	}
	stored.Start = start
	if step.input, err = marshalStepInput(stored); err != nil {
		return err
	}
	step.Status, step.BatchID, step.Message = "waiting", start.BatchID, "正在下发到服务器"
	if err := o.Deployments.Audit.Record(ctx, job.CreatedBy, "发布隧道与规则", start.BatchID, "成功", job.remote); err != nil {
		return err
	}
	return nil
}

// adopt finds what an interrupted step already submitted: the newest record
// of the step's kind the job's author created for the node since the step
// started. It answers false when nothing was submitted.
func (o *OperationRunner) adopt(ctx context.Context, job OperationJob, step *OperationStep) (bool, error) {
	db := o.Repository.Database
	var err error
	switch step.Action {
	case stepPublishChanged, stepBaseline:
		err = db.QueryRowContext(ctx, "SELECT c.id,coalesce(b.batch_id,'') FROM config_revisions c LEFT JOIN deployment_targets t ON t.revision=c.id LEFT JOIN deployment_batch_items b ON b.revision=c.id WHERE coalesce(t.node_id,b.node_id,'')=? AND c.author=? AND c.created_at>=? AND c.status<>'draft' ORDER BY c.id DESC LIMIT 1", step.NodeID, job.CreatedBy, step.SubmittedAt).Scan(&step.Revision, &step.BatchID)
		if err == nil {
			step.Status, step.Message = "waiting", fmt.Sprintf("配置 #%d 已提交，等待服务器确认", step.Revision)
		}
	case stepCoreInstall:
		input, inputErr := operationStepInput[coreInstallStepInput](*step)
		if inputErr != nil {
			return false, inputErr
		}
		err = db.QueryRowContext(ctx, "SELECT id FROM core_update_tasks WHERE node_id=? AND component=? AND created_by=? AND created_at>=? ORDER BY created_at DESC LIMIT 1", step.NodeID, input.Component, job.CreatedBy, step.SubmittedAt).Scan(&step.TaskID)
		if err == nil {
			step.Status, step.Message = "waiting", "正在安装 "+coreLabel(input.Component)
			if !input.Wait {
				step.Status, step.Message = "success", "已排队 "+coreLabel(input.Component)
			}
		}
	case stepAgentUpdate:
		err = db.QueryRowContext(ctx, "SELECT id FROM agent_system_update_tasks WHERE node_id=? AND created_by=? AND created_at>=? ORDER BY created_at DESC LIMIT 1", step.NodeID, job.CreatedBy, step.SubmittedAt).Scan(&step.TaskID)
		if err == nil {
			step.Status, step.Message = "success", "已排队升级 Agent"
		}
	case stepTunnelPublish:
		var batchID string
		err = db.QueryRowContext(ctx, "SELECT id FROM deployment_batches WHERE name=? AND author=? AND created_at>=? AND tunnel_publication_json IS NOT NULL ORDER BY created_at DESC LIMIT 1", "隧道与规则发布", job.CreatedBy, step.SubmittedAt).Scan(&batchID)
		if err == nil {
			stored, inputErr := operationStepInput[tunnelPublishStepInput](*step)
			if inputErr != nil {
				return false, inputErr
			}
			stored.Start.BatchID = batchID
			if step.input, err = marshalStepInput(stored); err != nil {
				return false, err
			}
			step.Status, step.BatchID, step.Message = "waiting", batchID, "正在下发到服务器"
		}
	default:
		return false, fmt.Errorf("unknown operation step %q", step.Action)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// wait follows a waiting step until it settles, times out or ctx ends. A
// panel restart resumes the wait from the stored submission time.
func (o *OperationRunner) wait(ctx context.Context, job OperationJob, step *OperationStep) error {
	limit := map[string]time.Duration{stepPublishChanged: publishStepWait, stepBaseline: baselineWait, stepCoreInstall: coreInstallWait, stepTunnelPublish: tunnelStepWait}[step.Action]
	started, err := time.Parse(time.RFC3339Nano, step.SubmittedAt)
	if err != nil {
		return fmt.Errorf("operation step %d submission time: %w", step.Position, err)
	}
	deadline := started.Add(limit)
	for {
		done, err := o.check(ctx, step)
		if err != nil {
			return err
		}
		if !done && time.Now().After(deadline) {
			o.timeout(step)
			done = true
		}
		if done {
			return o.Repository.saveOperationStep(ctx, job.ID, step)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(o.poll()):
		}
	}
}

// check reads a waiting step's outcome and records it on the step when it
// settled.
func (o *OperationRunner) check(ctx context.Context, step *OperationStep) (bool, error) {
	db := o.Repository.Database
	switch step.Action {
	case stepPublishChanged:
		if step.BatchID != "" {
			var status string
			if err := db.QueryRowContext(ctx, "SELECT status FROM deployment_batches WHERE id=?", step.BatchID).Scan(&status); err != nil {
				return false, err
			}
			switch status {
			case "deploying", "rolling_back":
				return false, nil
			case "success":
				step.Status, step.Message = "success", fmt.Sprintf("配置 #%d 已生效", step.Revision)
			case "failed":
				step.Status, step.Message = "failed", fmt.Sprintf("批次发布失败，配置 #%d", step.Revision)
			case "rolled_back":
				step.Status, step.Message = "failed", fmt.Sprintf("批次已回滚，配置 #%d", step.Revision)
			case "rollback_failed":
				step.Status, step.Message = "unconfirmed", "批次回滚失败，仍可能占用服务器。批次 "+step.BatchID
			default:
				step.Status, step.Message = "unconfirmed", fmt.Sprintf("批次 %s 状态未确认（%s）", step.BatchID, status)
			}
			return true, nil
		}
		status, code, err := o.revisionOutcome(ctx, step)
		if err != nil {
			return false, err
		}
		step.ResultCode = code
		switch status {
		case "pending":
			return false, nil
		case "success":
			step.Status, step.Message = "success", fmt.Sprintf("配置 #%d 已生效", step.Revision)
		case "failed":
			step.Status = "failed"
			if code == "rollback_failed" {
				step.Status = "unconfirmed"
			}
			step.Message = fmt.Sprintf("配置 #%d 发布失败", step.Revision)
		case "rollback", "rolled_back":
			step.Status, step.Message = "failed", fmt.Sprintf("配置 #%d 已回滚", step.Revision)
		default:
			step.Status, step.Message = "unconfirmed", fmt.Sprintf("配置 #%d 状态未确认", step.Revision)
		}
		return true, nil
	case stepBaseline:
		current, err := o.Repository.Current(ctx, step.NodeID)
		if err != nil {
			return false, err
		}
		if current >= step.Revision {
			step.Status, step.Message = "success", fmt.Sprintf("基础配置 #%d 已生效", step.Revision)
			return true, nil
		}
		status, code, err := o.revisionOutcome(ctx, step)
		if err != nil {
			return false, err
		}
		if status == "failed" || status == "rollback" || status == "rolled_back" {
			reason := code
			if reason == "" {
				reason = status
			}
			step.Status, step.ResultCode = "failed", code
			step.Message = "基础配置发布失败（" + reason + "），节点保持原状"
			return true, nil
		}
		return false, nil
	case stepCoreInstall:
		input, err := operationStepInput[coreInstallStepInput](*step)
		if err != nil {
			return false, err
		}
		n, err := o.Repository.nodeForOperation(ctx, o.Deployments.Nodes, step.NodeID)
		if err != nil {
			if errors.Is(err, errNodeDeleted) || errors.Is(err, errNodeDisabled) {
				step.Status, step.Message = "failed", err.Error()
				return true, nil
			}
			return false, err
		}
		if node.SelectedCore(n.Capabilities, input.Component) != nil {
			step.Status, step.Message = "success", coreLabel(input.Component)+" 已安装"
			return true, nil
		}
		var status, raw string
		err = db.QueryRowContext(ctx, "SELECT status,coalesce(result_json,'') FROM core_update_tasks WHERE id=?", step.TaskID).Scan(&status, &raw)
		if errors.Is(err, sql.ErrNoRows) {
			step.Status, step.Message = "failed", "安装任务记录已不存在"
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if status == "queued" || status == "running" || status == "success" {
			return false, nil
		}
		label := map[string]string{"rejected": "节点拒绝", "rolled_back": "已回退", "failed_closed": "未确认已关闭", "cleared": "已清除", "superseded": "已由重装接替"}[status]
		if label == "" {
			label = status
		}
		var result release.UpdateResult
		if raw != "" && json.Unmarshal([]byte(raw), &result) == nil && result.Code != "" {
			label += "（" + result.Code + "）"
			step.ResultCode = result.Code
		}
		step.Status, step.Message = "failed", coreLabel(input.Component)+" 安装失败："+label
		return true, nil
	case stepTunnelPublish:
		stored, err := operationStepInput[tunnelPublishStepInput](*step)
		if err != nil {
			return false, err
		}
		result, finished, err := o.Tunnels.TunnelPublicationOutcome(ctx, stored.Start)
		if errors.Is(err, sql.ErrNoRows) {
			step.Status, step.Message = "failed", "发布记录已不存在（面板重启时已中止），请重新应用"
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if !finished {
			return false, nil
		}
		if err := storeTunnelResult(step, stored, result); err != nil {
			return false, err
		}
		step.Status, step.Message = "success", "已下发"
		if result.Status != "success" {
			step.Status, step.Message = "failed", tunnelResultProblem(result)
		}
		return true, nil
	}
	return false, fmt.Errorf("unknown operation step %q", step.Action)
}

// storeTunnelResult keeps the publication result next to the started batch.
func storeTunnelResult(step *OperationStep, stored tunnelPublishStepInput, result proxy.PublishResult) error {
	value := struct {
		tunnelPublishStepInput
		Result proxy.PublishResult `json:"result"`
	}{stored, result}
	raw, err := marshalStepInput(value)
	step.input = raw
	return err
}

func tunnelResultProblem(result proxy.PublishResult) string {
	if result.Status == "publishing" {
		return "已提交，服务器仍在应用，稍后刷新查看状态。"
	}
	if result.Status == "rollback_failed" {
		names := []string{}
		for _, s := range result.Servers {
			if s.Status == "rollback_failed" || s.Status == "applied" {
				names = append(names, s.NodeName)
			}
		}
		return "自动回滚失败，以下服务器可能仍运行新配置：" + strings.Join(names, "、") + "。"
	}
	parts := []string{}
	for _, s := range result.Servers {
		if s.Status != "applied" && s.Status != "unchanged" {
			message := s.Message
			if message == "" {
				message = s.Status
			}
			parts = append(parts, s.NodeName+"："+message)
		}
	}
	return strings.Join(parts, "；")
}

// revisionOutcome answers a revision's status and the node's result code.
func (o *OperationRunner) revisionOutcome(ctx context.Context, step *OperationStep) (string, string, error) {
	var status, code string
	err := o.Repository.Database.QueryRowContext(ctx, "SELECT c.status,coalesce(t.result_code,'') FROM config_revisions c LEFT JOIN deployment_targets t ON t.revision=c.id AND t.node_id=? WHERE c.id=?", step.NodeID, step.Revision).Scan(&status, &code)
	return status, code, err
}

// timeout records a step that did not settle within its limit.
func (o *OperationRunner) timeout(step *OperationStep) {
	switch step.Action {
	case stepPublishChanged:
		step.Status = "unconfirmed"
		if step.BatchID != "" {
			step.Message = "批次 " + step.BatchID + " 暂未确认，等待超时（节点可能离线）"
		} else {
			step.Message = fmt.Sprintf("配置 #%d 暂未确认，等待超时（节点可能离线）", step.Revision)
		}
	case stepBaseline:
		step.Status, step.Message = "failed", "基础配置发布超时，节点仍未确认"
	case stepCoreInstall:
		step.Status, step.Message = "failed", "等待安装超时（5 分钟）"
	case stepTunnelPublish:
		step.Status, step.Message = "unconfirmed", "已提交，服务器仍在应用，稍后刷新查看状态。"
	}
}
