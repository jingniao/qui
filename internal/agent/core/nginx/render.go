package nginx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"proxycontrol/internal/agent/core"
	"proxycontrol/pkg/contracts/desiredstate"
)

// validateDeadline bounds `nginx -t`, which parses the file and loads OpenSSL.
const validateDeadline = 10 * time.Second

// resolvConfPath is read at render time; tests point it at a fixture.
var resolvConfPath = ResolvConf

// Render builds the guard configuration from the routes and port injected with
// SetGuard. The state part the MultiRuntime passes carries no inbound for this
// core (inbounds cannot be assigned to nginx), so it is not read. The resolvers
// are read here, so a stored revision replays the same resolvers on rollback.
func (a *Adapter) Render(_ context.Context, state desiredstate.State) (core.RenderedConfig, error) {
	a.mu.Lock()
	routes, port := a.routes, a.port
	a.mu.Unlock()
	if len(state.Inbounds) > 0 {
		return core.RenderedConfig{}, errors.New("nginx owns no inbound")
	}
	if a.Directory == "" {
		return core.RenderedConfig{}, errors.New("nginx adapter requires a runtime directory")
	}
	directory, err := filepath.Abs(a.Directory)
	if err != nil {
		return core.RenderedConfig{}, err
	}
	resolvConf, err := os.ReadFile(resolvConfPath)
	if err != nil {
		return core.RenderedConfig{}, fmt.Errorf("nginx guard reads the node resolvers: %w", err)
	}
	text, err := RenderConfig(routes, port, filepath.ToSlash(directory), resolvConf)
	if err != nil {
		return core.RenderedConfig{}, err
	}
	data, err := json.Marshal(nativeConfig{Port: port, Routes: routes, Config: string(text)})
	if err != nil {
		return core.RenderedConfig{}, err
	}
	return core.RenderedConfig{NodeID: state.NodeID, Revision: state.Revision, Data: data, HealthEndpoints: []string{guardAddress(port)}}, nil
}

// Validate runs `nginx -t` on the candidate in a private file. It never touches
// the running child; a port Nginx cannot bind surfaces in the settle gate.
func (a *Adapter) Validate(ctx context.Context, configuration core.RenderedConfig) error {
	config, err := decodeNative(configuration.Data)
	if err != nil {
		return err
	}
	directory, err := filepath.Abs(a.Directory)
	if err != nil {
		return err
	}
	path, err := writePrivate(directory, ".validate-*.conf", []byte(config.Config))
	if err != nil {
		return err
	}
	defer os.Remove(path)
	deadline, cancel := context.WithTimeout(ctx, validateDeadline)
	defer cancel()
	command := exec.CommandContext(deadline, a.Path, append([]string{"-t", "-q"}, commandArguments(directory, path)...)...)
	diagnostics := &boundedOutput{limit: diagnosticOutputLimit}
	command.Stdout = diagnostics
	command.Stderr = diagnostics
	if err := command.Run(); err != nil {
		return core.NativeValidationError(deadline, fmt.Errorf("nginx native configuration validation failed: %w: %s", err, diagnostics.reason()))
	}
	return nil
}

// boundedOutput keeps the first part of a core's output, so a runaway child
// cannot fill the Agent's memory.
type boundedOutput struct {
	data  []byte
	limit int
	cut   bool
}

const diagnosticOutputLimit = 8 << 10

func (o *boundedOutput) Write(data []byte) (int, error) {
	room := o.limit - len(o.data)
	if room <= 0 {
		o.cut = o.cut || len(data) > 0
		return len(data), nil
	}
	if len(data) > room {
		o.data = append(o.data, data[:room]...)
		o.cut = true
	} else {
		o.data = append(o.data, data...)
	}
	return len(data), nil
}

func (o *boundedOutput) Bytes() []byte { return o.data }

// reason is the first line Nginx printed, which names the refused directive.
func (o *boundedOutput) reason() string {
	for index, b := range o.data {
		if b == '\n' {
			return string(o.data[:index])
		}
	}
	return string(o.data)
}

var _ io.Writer = (*boundedOutput)(nil)
