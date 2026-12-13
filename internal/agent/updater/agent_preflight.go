package updater

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"time"

	"proxycontrol/pkg/contracts/agentstorage"
	"proxycontrol/pkg/contracts/release"
)

var ErrAgentPreflight = errors.New("signed Agent storage compatibility preflight failed")

type AgentPreflight struct {
	ControlOnly bool                  `json:"control_only,omitempty"`
	Image       Image                 `json:"image"`
	Contract    agentstorage.Contract `json:"contract"`
}
type boundedProbeOutput struct {
	mu       sync.Mutex
	data     bytes.Buffer
	limit    int
	overflow bool
}

func (w *boundedProbeOutput) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(data) > w.limit-w.data.Len() {
		w.overflow = true
		return 0, ErrAgentPreflight
	}
	return w.data.Write(data)
}

// PreflightAgent only runs a verified, fixed local Agent image with the fixed
// information-only flag. It neither passes node paths/secrets nor changes the
// running process, signed acceptance sequence or installation journal.
func PreflightAgent(parent context.Context, directory string, candidate Candidate, policy release.Policy, current agentstorage.Contract) (AgentPreflight, error) {
	if candidate.Manifest.Component != "proxy-agent" || candidate.Manifest.OS != runtime.GOOS || candidate.Manifest.Architecture != runtime.GOARCH || candidate.Manifest != candidate.Signed.Manifest || candidate.SHA256 != candidate.Manifest.SHA256 || current.Validate() != nil {
		return AgentPreflight{}, ErrAgentPreflight
	}
	image := imageOf(candidate.Manifest)
	return retryAgentPreflight(parent, func(ctx context.Context) (AgentPreflight, error) {
		policy.Now = time.Now().UTC()
		if err := candidate.Signed.Verify(policy); err != nil {
			return AgentPreflight{}, errors.Join(ErrAgentPreflight, err)
		}
		if _, err := MaterializeImage(ctx, directory, candidate.Path, "proxy-agent", image); err != nil {
			return AgentPreflight{}, errors.Join(ErrAgentPreflight, fmt.Errorf("prepare Agent image: %w", err))
		}
		return probeAgentImage(ctx, directory, image, current)
	})
}

// Retry only the read-only probes and idempotent image preparation. A retry
// rechecks trust and the on-disk digest before executing the candidate.
func retryAgentPreflight(parent context.Context, attempt func(context.Context) (AgentPreflight, error)) (AgentPreflight, error) {
	for i := 0; ; i++ {
		if err := parent.Err(); err != nil {
			return AgentPreflight{}, errors.Join(ErrAgentPreflight, err)
		}
		ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
		result, err := attempt(ctx)
		cancel()
		timeout := errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, syscall.ETIMEDOUT)
		if !timeout || parent.Err() != nil {
			return result, err
		}
		if i == 1 {
			return AgentPreflight{}, fmt.Errorf("Agent preflight timed out after 2 attempts: %w", err)
		}
	}
}

// ProbeAgentImage rechecks a fixed image from authenticated installation
// history, including original local baselines whose sequence is zero. It does
// not authenticate a release or accept a digest supplied by a remote caller.
func ProbeAgentImage(parent context.Context, directory string, image Image, current agentstorage.Contract) (AgentPreflight, error) {
	if current.Validate() != nil {
		return AgentPreflight{}, ErrAgentPreflight
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	return probeAgentImage(ctx, directory, image, current)
}

func probeAgentImage(ctx context.Context, directory string, image Image, current agentstorage.Contract) (AgentPreflight, error) {
	path, err := ResolveImage(ctx, directory, "proxy-agent", image)
	if err != nil {
		return AgentPreflight{}, errors.Join(ErrAgentPreflight, err)
	}
	stdout, stderr, err := runAgentProbe(ctx, path, "--storage-contract", "--storage-contract-version=2")
	if err != nil || len(stderr) != 0 {
		return AgentPreflight{}, errors.Join(ErrAgentPreflight, err, fmt.Errorf("storage contract v2 probe: stderr=%q", stderr))
	}
	descriptor, err := agentstorage.Decode(stdout)
	if err != nil {
		return AgentPreflight{}, errors.Join(ErrAgentPreflight, err)
	}
	if descriptor.AgentVersion != image.Version || descriptor.OS != runtime.GOOS || descriptor.Architecture != runtime.GOARCH || descriptor.AgentRecoveryProtocol != 1 {
		return AgentPreflight{}, ErrAgentPreflight
	}
	// Verify the image again after the probe; the report never replaces signed
	// byte identity. Callers must still resolve the image at the real handoff.
	if _, err := ResolveImage(ctx, directory, "proxy-agent", image); err != nil {
		return AgentPreflight{}, errors.Join(ErrAgentPreflight, err)
	}
	out, diagnostic, err := runAgentProbe(ctx, path, "--control-only-contract")
	if err != nil || len(diagnostic) != 0 || string(out) != "proxy-agent-control-only-v1 "+image.Version+"\n" {
		return AgentPreflight{}, errors.Join(ErrAgentPreflight, err, fmt.Errorf("control-only contract probe: stdout=%q stderr=%q", out, diagnostic))
	}
	if _, err := ResolveImage(ctx, directory, "proxy-agent", image); err != nil {
		return AgentPreflight{}, err
	}
	descriptor, err = agentstorage.WithRequiredWriter(descriptor, current)
	if err != nil {
		return AgentPreflight{}, ErrAgentPreflight
	}
	return AgentPreflight{Image: image, Contract: descriptor, ControlOnly: true}, nil
}

func runAgentProbe(ctx context.Context, path string, args ...string) ([]byte, []byte, error) {
	stdout := &boundedProbeOutput{limit: agentstorage.MaxContractBytes}
	stderr := &boundedProbeOutput{limit: 8192}
	command := exec.CommandContext(ctx, path, args...)
	command.WaitDelay = 2 * time.Second
	command.Stdout, command.Stderr = stdout, stderr
	command.Env = []string{}
	for _, name := range []string{"SystemRoot", "WINDIR", "TEMP", "TMP", "LANG"} {
		if value, ok := os.LookupEnv(name); ok {
			command.Env = append(command.Env, name+"="+value)
		}
	}
	err := command.Run()
	if stdout.overflow || stderr.overflow {
		return nil, nil, ErrAgentPreflight
	}
	if err != nil && ctx.Err() != nil {
		err = errors.Join(ctx.Err(), err)
	}
	return stdout.data.Bytes(), stderr.data.Bytes(), err
}
