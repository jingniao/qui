package deployment

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"proxycontrol/internal/panel/proxy"
	"proxycontrol/pkg/contracts/desiredstate"
)

// The operation tests drive the runner against the publish panel fixture. The
// node's answer is written straight into the deployment tables, the way the
// Agent's result handler leaves them, so each test controls when a step
// settles.

func (p *publishPanel) runner() *OperationRunner {
	return &OperationRunner{Repository: p.handler.Repository, Deployments: p.handler, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), PollInterval: 5 * time.Millisecond}
}

func (p *publishPanel) exec(query string, args ...any) {
	p.t.Helper()
	if _, err := p.database.ExecContext(p.ctx, query, args...); err != nil {
		p.t.Fatal(err)
	}
}

// seedPublished gives a node an applied revision whose inbound intent differs
// from its drafts, so the node has a change to publish.
func (p *publishPanel) seedPublished(nodeID string) int64 {
	p.t.Helper()
	revision, err := p.handler.Repository.CreateWithInboundIntent(p.ctx, desiredstate.Baseline(nodeID, nil), []string{"retired-inbound"}, "seed", "seed")
	if err != nil {
		p.t.Fatal(err)
	}
	p.exec("UPDATE config_revisions SET status='success' WHERE id=?", revision.ID)
	p.exec("INSERT INTO node_runtime_state(node_id,revision) VALUES(?,?) ON CONFLICT(node_id) DO UPDATE SET revision=excluded.revision", nodeID, revision.ID)
	return revision.ID
}

// settle records the node's answer to a revision.
func (p *publishPanel) settle(nodeID string, revision int64, status, code string) {
	p.t.Helper()
	p.exec("UPDATE deployment_targets SET status=?,result_code=?,updated_at=? WHERE revision=? AND node_id=?", status, code, now(), revision, nodeID)
	p.exec("UPDATE config_revisions SET status=? WHERE id=?", status, revision)
	if status == "success" {
		p.exec("INSERT INTO node_runtime_state(node_id,revision) VALUES(?,?) ON CONFLICT(node_id) DO UPDATE SET revision=excluded.revision", nodeID, revision)
	}
}

func (p *publishPanel) operation(jobID string) OperationJob {
	p.t.Helper()
	job, err := p.handler.Repository.OperationJob(p.ctx, jobID)
	if err != nil {
		p.t.Fatal(err)
	}
	return job
}

// waitStep waits until a step reaches one of the statuses and answers it.
func (p *publishPanel) waitStep(jobID string, position int, statuses ...string) OperationStep {
	p.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		job := p.operation(jobID)
		if position < len(job.Steps) {
			for _, status := range statuses {
				if job.Steps[position].Status == status {
					return job.Steps[position]
				}
			}
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("step %d never reached %v: %+v", position, statuses, job.Steps)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// start runs a job like the runner's goroutine does; the channel answers when
// it returns.
func start(ctx context.Context, o *OperationRunner, jobID string) <-chan error {
	done := make(chan error, 1)
	go func() { done <- o.runJob(ctx, jobID) }()
	return done
}

func finished(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the operation job did not return")
	}
}

func (p *publishPanel) nodePublishJob(nodeIDs ...string) OperationJob {
	p.t.Helper()
	steps := []OperationStep{}
	for _, nodeID := range nodeIDs {
		steps = append(steps, OperationStep{NodeID: nodeID, NodeName: nodeID, Action: stepPublishChanged})
	}
	job, err := p.handler.Repository.CreateOperationJob(p.ctx, OperationNodePublish, "owner", "192.0.2.1:1", nodePublishInput{Summary: "发布节点策略", NodeIDs: nodeIDs}, steps)
	if err != nil {
		p.t.Fatal(err)
	}
	return job
}

func (p *publishPanel) revisionCount(nodeID string) int {
	p.t.Helper()
	_, total, err := p.handler.Repository.ListForNode(p.ctx, nodeID, 1, 100)
	if err != nil {
		p.t.Fatal(err)
	}
	return total
}

// A batch of one node may reserve the next selected server, so the runner
// submits the next node only after the previous one settled.
func TestNodePublishJobPublishesOneNodeAtATime(t *testing.T) {
	p := newPublishPanel(t)
	p.seedPublished(p.nodeA)
	p.seedPublished(p.nodeB)
	job := p.nodePublishJob(p.nodeA, p.nodeB)
	done := start(p.ctx, p.runner(), job.ID)

	first := p.waitStep(job.ID, 0, "waiting")
	if first.Revision < 1 || !strings.Contains(first.Message, "等待服务器确认") {
		t.Fatalf("first step %+v", first)
	}
	time.Sleep(50 * time.Millisecond)
	if second := p.operation(job.ID).Steps[1]; second.Status != "queued" || second.Revision != 0 {
		t.Fatalf("the second node was submitted before the first settled: %+v", second)
	}
	// The seed has no deployment target, so the node's history counts only
	// published revisions.
	if count := p.revisionCount(p.nodeB); count != 0 {
		t.Fatalf("node B has %d published revisions before its turn", count)
	}
	p.settle(p.nodeA, first.Revision, "success", "success")
	second := p.waitStep(job.ID, 1, "waiting")
	p.settle(p.nodeB, second.Revision, "success", "success")
	finished(t, done)

	job = p.operation(job.ID)
	if job.Status != "succeeded" || job.Steps[0].Status != "success" || job.Steps[1].Status != "success" {
		t.Fatalf("job %s steps %+v", job.Status, job.Steps)
	}
	if len(p.audit.actions) != 2 || p.audit.actions[0] != "发布节点配置" || p.audit.targets[1] != p.nodeB {
		t.Fatalf("publication audit %v %v", p.audit.actions, p.audit.targets)
	}
}

// A failed node does not stop the job; a node without changes is skipped.
func TestNodePublishJobContinuesAfterFailureAndSkipsUnchanged(t *testing.T) {
	p := newPublishPanel(t)
	p.seedPublished(p.nodeA)
	job := p.nodePublishJob(p.nodeA, p.nodeB)
	done := start(p.ctx, p.runner(), job.ID)
	first := p.waitStep(job.ID, 0, "waiting")
	p.settle(p.nodeA, first.Revision, "failed", "health_failed")
	finished(t, done)

	job = p.operation(job.ID)
	if job.Status != "finished_with_errors" {
		t.Fatalf("job status %s", job.Status)
	}
	if s := job.Steps[0]; s.Status != "failed" || s.ResultCode != "health_failed" {
		t.Fatalf("failed node step %+v", s)
	}
	if s := job.Steps[1]; s.Status != "unchanged" || s.Message != "配置已是最新" {
		t.Fatalf("unchanged node step %+v", s)
	}
}

// An unconfirmed node pauses the job and leaves the rest unsubmitted until the
// Owner continues, skips it or ends the job.
func TestNodePublishJobPausesOnUnconfirmedNode(t *testing.T) {
	p := newPublishPanel(t)
	p.seedPublished(p.nodeA)
	job := p.nodePublishJob(p.nodeA, p.nodeB)
	o := p.runner()
	done := start(p.ctx, o, job.ID)
	first := p.waitStep(job.ID, 0, "waiting")
	p.settle(p.nodeA, first.Revision, "failed", "rollback_failed")
	finished(t, done)

	job = p.operation(job.ID)
	if job.Status != "paused" || job.Steps[0].Status != "unconfirmed" || job.Steps[1].Status != "not_submitted" {
		t.Fatalf("job %s steps %+v", job.Status, job.Steps)
	}
	if ids, err := p.handler.Repository.runnableOperationJobs(p.ctx); err != nil || len(ids) != 0 {
		t.Fatalf("a paused job is runnable: %v %v", ids, err)
	}

	// Continuing reads the paused node again; it is still unconfirmed.
	if err := p.handler.Repository.ResumeOperationJob(p.ctx, job.ID, false); err != nil {
		t.Fatal(err)
	}
	if s := p.operation(job.ID).Steps; s[0].Status != "waiting" || s[1].Status != "queued" {
		t.Fatalf("resumed steps %+v", s)
	}
	finished(t, start(p.ctx, o, job.ID))
	if job = p.operation(job.ID); job.Status != "paused" || job.Steps[0].Status != "unconfirmed" {
		t.Fatalf("re-checked job %s steps %+v", job.Status, job.Steps)
	}

	// Skipping keeps the node unconfirmed and publishes the next one.
	if err := p.handler.Repository.ResumeOperationJob(p.ctx, job.ID, true); err != nil {
		t.Fatal(err)
	}
	finished(t, start(p.ctx, o, job.ID))
	job = p.operation(job.ID)
	if job.Status != "finished_with_errors" || job.Steps[0].Status != "unconfirmed" || job.Steps[1].Status != "unchanged" {
		t.Fatalf("skipped job %s steps %+v", job.Status, job.Steps)
	}
	if err := p.handler.Repository.ResumeOperationJob(p.ctx, job.ID, false); !errors.Is(err, ErrOperationState) {
		t.Fatalf("resuming a finished job: %v", err)
	}
}

// Ending a paused job leaves the remaining nodes unsubmitted.
func TestCancelPausedNodePublishJob(t *testing.T) {
	p := newPublishPanel(t)
	p.seedPublished(p.nodeA)
	job := p.nodePublishJob(p.nodeA, p.nodeB)
	done := start(p.ctx, p.runner(), job.ID)
	first := p.waitStep(job.ID, 0, "waiting")
	p.settle(p.nodeA, first.Revision, "failed", "rollback_failed")
	finished(t, done)
	if err := p.handler.Repository.CancelOperationJob(p.ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	job = p.operation(job.ID)
	if job.Status != "canceled" || job.Steps[1].Status != "not_submitted" {
		t.Fatalf("canceled job %s steps %+v", job.Status, job.Steps)
	}
	if p.revisionCount(p.nodeB) != 0 {
		t.Fatal("a canceled job published the remaining node")
	}
	if err := p.handler.Repository.CancelOperationJob(p.ctx, job.ID); !errors.Is(err, ErrOperationState) {
		t.Fatalf("canceling twice: %v", err)
	}
}

// A panel that stopped between the submission and its record adopts the
// submitted revision instead of publishing the node again.
func TestOperationStepAdoptsInterruptedSubmission(t *testing.T) {
	p := newPublishPanel(t)
	p.seedPublished(p.nodeA)
	job := p.nodePublishJob(p.nodeA)
	step := job.Steps[0]
	claimed, err := p.handler.Repository.claimOperationStep(p.ctx, job.ID, &step)
	if err != nil || !claimed {
		t.Fatalf("claim: %v %v", claimed, err)
	}
	publication, err := p.handler.publishOne(p.ctx, p.nodeA, "发布节点策略", "owner", "192.0.2.1:1", true)
	if err != nil {
		t.Fatal(err)
	}
	before := p.revisionCount(p.nodeA)
	done := start(p.ctx, p.runner(), job.ID)
	waiting := p.waitStep(job.ID, 0, "waiting")
	if waiting.Revision != publication.Revision {
		t.Fatalf("the step follows revision %d, want the submitted %d", waiting.Revision, publication.Revision)
	}
	p.settle(p.nodeA, publication.Revision, "success", "success")
	finished(t, done)
	if after := p.revisionCount(p.nodeA); after != before {
		t.Fatalf("the interrupted step was submitted again: %d revisions, want %d", after, before)
	}
	if job = p.operation(job.ID); job.Status != "succeeded" {
		t.Fatalf("job %s steps %+v", job.Status, job.Steps)
	}
}

// Only one unfinished job of a kind exists; other kinds are independent.
func TestOperationJobOneActivePerKind(t *testing.T) {
	p := newPublishPanel(t)
	first := p.nodePublishJob(p.nodeA)
	_, err := p.handler.Repository.CreateOperationJob(p.ctx, OperationNodePublish, "owner", "", nodePublishInput{Summary: "x", NodeIDs: []string{p.nodeB}}, []OperationStep{{NodeID: p.nodeB, NodeName: "B", Action: stepPublishChanged}})
	var active *OperationActiveError
	if !errors.As(err, &active) || active.JobID != first.ID {
		t.Fatalf("a second node publish job: %v", err)
	}
	if _, err := p.handler.Repository.CreateOperationJob(p.ctx, OperationCoreInstall, "owner", "", coreInstallInput{NodeID: p.nodeB, Component: "nginx"}, []OperationStep{{NodeID: p.nodeB, NodeName: "B", Action: stepCoreInstall}}); err != nil {
		t.Fatalf("another kind was refused: %v", err)
	}
	current, ok, err := p.handler.Repository.CurrentOperationJob(p.ctx, OperationNodePublish)
	if err != nil || !ok || current.ID != first.ID {
		t.Fatalf("current job %+v %v %v", current, ok, err)
	}
	if err := p.handler.Repository.CancelOperationJob(p.ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.handler.Repository.CreateOperationJob(p.ctx, OperationNodePublish, "owner", "", nodePublishInput{Summary: "x", NodeIDs: []string{p.nodeB}}, []OperationStep{{NodeID: p.nodeB, NodeName: "B", Action: stepPublishChanged}}); err != nil {
		t.Fatalf("a new job after cancel: %v", err)
	}
}

func (p *publishPanel) baselineUpgradeJob(nodeID, version string) OperationJob {
	p.t.Helper()
	upgrade := OperationStep{NodeID: nodeID, NodeName: nodeID, Action: stepAgentUpdate}
	var err error
	if upgrade.input, err = marshalStepInput(agentUpdateStepInput{Version: version}); err != nil {
		p.t.Fatal(err)
	}
	job, err := p.handler.Repository.CreateOperationJob(p.ctx, OperationBaselineUpgrade, "owner", "", baselineUpgradeInput{}, []OperationStep{{NodeID: nodeID, NodeName: nodeID, Action: stepBaseline}, upgrade})
	if err != nil {
		p.t.Fatal(err)
	}
	return job
}

// The upgrade is queued only after the node confirmed its baseline, and a
// failed baseline leaves it unqueued.
func TestBaselineUpgradeJobWaitsForBaseline(t *testing.T) {
	p := newPublishPanel(t)
	p.markOnline(p.nodeA)
	job := p.baselineUpgradeJob(p.nodeA, "not-a-version")
	done := start(p.ctx, p.runner(), job.ID)
	baseline := p.waitStep(job.ID, 0, "waiting")
	time.Sleep(50 * time.Millisecond)
	if s := p.operation(job.ID).Steps[1]; s.Status != "queued" {
		t.Fatalf("the upgrade ran before the baseline was confirmed: %+v", s)
	}
	p.settle(p.nodeA, baseline.Revision, "success", "success")
	finished(t, done)
	job = p.operation(job.ID)
	if job.Steps[0].Status != "success" {
		t.Fatalf("baseline step %+v", job.Steps[0])
	}
	// The invalid version proves the upgrade was attempted after the baseline.
	if s := job.Steps[1]; s.Status != "failed" || !strings.HasPrefix(s.Message, "Agent 升级未排队") {
		t.Fatalf("upgrade step %+v", s)
	}
	if job.Status != "finished_with_errors" {
		t.Fatalf("job status %s", job.Status)
	}
}

func TestBaselineUpgradeJobStopsAfterFailedBaseline(t *testing.T) {
	p := newPublishPanel(t)
	p.markOnline(p.nodeA)
	job := p.baselineUpgradeJob(p.nodeA, "1.15.0")
	done := start(p.ctx, p.runner(), job.ID)
	baseline := p.waitStep(job.ID, 0, "waiting")
	p.settle(p.nodeA, baseline.Revision, "rollback", "apply_failed")
	finished(t, done)
	job = p.operation(job.ID)
	if s := job.Steps[0]; s.Status != "failed" || !strings.Contains(s.Message, "apply_failed") {
		t.Fatalf("baseline step %+v", s)
	}
	if s := job.Steps[1]; s.Status != "not_submitted" || s.Message != "基础配置未完成，未排队" {
		t.Fatalf("upgrade step %+v", s)
	}
}

// fakeTunnels answers the tunnel planning and publication the runner drives.
type fakeTunnels struct {
	mu       sync.Mutex
	plans    int
	starts   int
	startErr []error
	plan     proxy.PublishPlan
}

func (f *fakeTunnels) PlanTunnels(context.Context, proxy.PublishSelection) (proxy.PublishPlan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.plans++
	return f.plan, nil
}

func (f *fakeTunnels) StartTunnelPublication(context.Context, proxy.PublishSelection, string, proxy.AccessReader) (proxy.TunnelStart, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts++
	if len(f.startErr) > 0 {
		err := f.startErr[0]
		f.startErr = f.startErr[1:]
		if err != nil {
			return proxy.TunnelStart{}, err
		}
	}
	return proxy.TunnelStart{BatchID: "batch", Servers: []proxy.GostInstallNode{{NodeID: "n", Name: "香港"}}}, nil
}

func (f *fakeTunnels) TunnelPublicationOutcome(_ context.Context, start proxy.TunnelStart) (proxy.PublishResult, bool, error) {
	return proxy.PublishResult{Status: "success", BatchID: start.BatchID, Servers: []proxy.PublishServerResult{{NodeID: "n", NodeName: "香港", Status: "applied"}}, GostRemovable: []proxy.GostInstallNode{}}, true, nil
}

func (p *publishPanel) tunnelJob(tunnels *fakeTunnels, plan proxy.PublishPlan) OperationJob {
	p.t.Helper()
	steps, err := p.handler.tunnelSteps(p.ctx, plan, false)
	if err != nil {
		p.t.Fatal(err)
	}
	job, err := p.handler.Repository.CreateOperationJob(p.ctx, OperationTunnelApply, "owner", "", tunnelApplyInput{Selection: proxy.PublishSelection{TunnelIDs: []string{"t"}, RuleIDs: []string{}}}, steps)
	if err != nil {
		p.t.Fatal(err)
	}
	return job
}

type tunnelJobResult struct {
	Publish *proxy.PublishResult `json:"publish"`
	Error   *operationError      `json:"error"`
}

func decodeTunnelResult(t *testing.T, job OperationJob) tunnelJobResult {
	t.Helper()
	var result tunnelJobResult
	if len(job.Result) > 0 {
		if err := json.Unmarshal(job.Result, &result); err != nil {
			t.Fatal(err)
		}
	}
	return result
}

// A server that cannot get GOST keeps the tunnels from being published.
func TestTunnelApplyJobDoesNotPublishAfterFailedInstall(t *testing.T) {
	p := newPublishPanel(t)
	tunnels := &fakeTunnels{}
	o := p.runner()
	o.Tunnels = tunnels
	job := p.tunnelJob(tunnels, proxy.PublishPlan{OK: true, InstallGost: []proxy.GostInstallNode{{NodeID: p.nodeB, Name: "Node B"}}})
	if len(job.Steps) != 3 || job.Steps[0].Action != stepBaseline || job.Steps[1].Action != stepCoreInstall || job.Steps[2].Action != stepTunnelPublish {
		t.Fatalf("tunnel steps %+v", job.Steps)
	}
	finished(t, start(p.ctx, o, job.ID))
	job = p.operation(job.ID)
	if job.Status != "failed" || !strings.Contains(job.Message, "GOST 安装未全部成功") {
		t.Fatalf("job %s %q", job.Status, job.Message)
	}
	if s := job.Steps[1]; s.Status != "not_submitted" {
		t.Fatalf("install after a failed baseline %+v", s)
	}
	if tunnels.starts != 0 {
		t.Fatal("the tunnels were published although GOST is missing")
	}
}

// A server that lost GOST after planning gets one more round, then the job
// publishes and keeps the publication result.
func TestTunnelApplyJobReplansOnceWhenGOSTDisappears(t *testing.T) {
	p := newPublishPanel(t)
	tunnels := &fakeTunnels{startErr: []error{&apiFailure{Status: 409, Code: "gost_install_required", Message: "需要先安装 GOST"}}, plan: proxy.PublishPlan{OK: true}}
	o := p.runner()
	o.Tunnels = tunnels
	job := p.tunnelJob(tunnels, proxy.PublishPlan{OK: true})
	finished(t, start(p.ctx, o, job.ID))
	job = p.operation(job.ID)
	if job.Status != "succeeded" || tunnels.plans != 1 || tunnels.starts != 2 {
		t.Fatalf("job %s plans %d starts %d steps %+v", job.Status, tunnels.plans, tunnels.starts, job.Steps)
	}
	if len(job.Steps) != 2 || job.Steps[0].Status != "not_submitted" || job.Steps[1].Status != "success" {
		t.Fatalf("tunnel steps %+v", job.Steps)
	}
	result := decodeTunnelResult(t, job)
	if result.Publish == nil || result.Publish.Status != "success" || result.Publish.BatchID != "batch" {
		t.Fatalf("job result %+v", result)
	}
	if len(p.audit.actions) != 1 || p.audit.actions[0] != "发布隧道与规则" {
		t.Fatalf("audit %v", p.audit.actions)
	}

	// A second disappearance is reported instead of retried again.
	again := &fakeTunnels{startErr: []error{&apiFailure{Code: "gost_install_required", Message: "需要先安装 GOST"}, &apiFailure{Code: "gost_install_required", Message: "需要先安装 GOST"}}, plan: proxy.PublishPlan{OK: true}}
	o.Tunnels = again
	job = p.tunnelJob(again, proxy.PublishPlan{OK: true})
	finished(t, start(p.ctx, o, job.ID))
	job = p.operation(job.ID)
	if job.Status != "failed" || again.starts != 2 || decodeTunnelResult(t, job).Error.Code != "gost_install_required" {
		t.Fatalf("job %s starts %d result %s", job.Status, again.starts, job.Result)
	}
}

// The HTTP API creates a job, refuses a second one of the same kind and is
// Owner-only.
func TestOperationJobHTTP(t *testing.T) {
	p := newPublishPanel(t)
	runner := p.runner()
	h := &OperationHandler{Deployments: p.handler, Runner: runner, Tunnels: &fakeTunnels{plan: proxy.PublishPlan{OK: false, Message: "端口冲突", Conflicts: []proxy.PublishConflict{}}}}
	mux := http.NewServeMux()
	h.Register(mux)
	call := func(method, path, body string, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(cookie)
		request.Header.Set("X-CSRF-Token", csrf)
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, request)
		return recorder
	}
	owner, csrf := p.session("Owner")
	viewer, viewerCSRF := p.session("Viewer")
	if r := call("POST", "/api/v1/operation-jobs/node-publish", `{"nodeIds":["`+p.nodeA+`"],"summary":"发布节点策略"}`, viewer, viewerCSRF); r.Code != 403 {
		t.Fatalf("viewer created a job: %d %s", r.Code, r.Body.String())
	}
	created := call("POST", "/api/v1/operation-jobs/node-publish", `{"nodeIds":["`+p.nodeA+`","`+p.nodeA+`","`+p.nodeB+`"],"summary":"发布节点策略"}`, owner, csrf)
	if created.Code != 202 {
		t.Fatalf("create: %d %s", created.Code, created.Body.String())
	}
	var job OperationJob
	if err := json.Unmarshal(created.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if job.Kind != OperationNodePublish || job.Status != "running" || len(job.Steps) != 2 || job.Steps[0].NodeName != "Node A" {
		t.Fatalf("created job %+v", job)
	}
	if r := call("POST", "/api/v1/operation-jobs/node-publish", `{"nodeIds":["`+p.nodeB+`"],"summary":"发布节点策略"}`, owner, csrf); r.Code != 409 || !strings.Contains(r.Body.String(), "operation_job_active") || !strings.Contains(r.Body.String(), job.ID) {
		t.Fatalf("second job: %d %s", r.Code, r.Body.String())
	}
	if r := call("GET", "/api/v1/operation-jobs/current?kind=node_publish", "", owner, csrf); r.Code != 200 || !strings.Contains(r.Body.String(), job.ID) {
		t.Fatalf("current: %d %s", r.Code, r.Body.String())
	}
	if r := call("GET", "/api/v1/operation-jobs/current?kind=core_install", "", owner, csrf); r.Code != 204 {
		t.Fatalf("current of a kind that never ran: %d %s", r.Code, r.Body.String())
	}
	if r := call("GET", "/api/v1/operation-jobs/current?kind=other", "", owner, csrf); r.Code != 400 {
		t.Fatalf("unknown kind: %d", r.Code)
	}
	if r := call("POST", "/api/v1/operation-jobs/"+job.ID+"/resume", `{"skipCurrent":false}`, owner, csrf); r.Code != 409 {
		t.Fatalf("resuming a running job: %d %s", r.Code, r.Body.String())
	}
	if r := call("POST", "/api/v1/operation-jobs/"+job.ID+"/cancel", `{}`, owner, csrf); r.Code != 200 || !strings.Contains(r.Body.String(), `"canceled"`) {
		t.Fatalf("cancel: %d %s", r.Code, r.Body.String())
	}
	// A refused tunnel plan creates no job and answers the plan.
	if r := call("POST", "/api/v1/tunnels/apply", `{"tunnelIds":["t"],"ruleIds":[]}`, owner, csrf); r.Code != 200 || !strings.Contains(r.Body.String(), `"job":null`) || !strings.Contains(r.Body.String(), "端口冲突") {
		t.Fatalf("refused plan: %d %s", r.Code, r.Body.String())
	}
	if _, ok, err := p.handler.Repository.CurrentOperationJob(p.ctx, OperationTunnelApply); err != nil || ok {
		t.Fatalf("a refused plan created a job: %v %v", ok, err)
	}
	for _, action := range []string{"创建后台操作：发布节点策略", "停止后台操作"} {
		found := false
		for _, recorded := range p.audit.actions {
			found = found || recorded == action
		}
		if !found {
			t.Fatalf("audit %v lacks %s", p.audit.actions, action)
		}
	}
}
