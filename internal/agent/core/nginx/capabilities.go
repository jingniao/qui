package nginx

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	pb "proxycontrol/pkg/contracts/agentpb"
)

// versionPattern reads `nginx version: nginx/1.30.8` from `nginx -V`.
var versionPattern = regexp.MustCompile(`(?m)^nginx version: nginx/([0-9]+\.[0-9]+\.[0-9]+)`)

// requiredModules are the configure flags the guard configuration needs:
// stream proxying, the SNI preread and the TLS reject listener.
var requiredModules = []string{"--with-stream", "--with-stream_ssl_module", "--with-stream_ssl_preread_module"}

// Supported reports whether this platform runs the qui Nginx build: one static
// linux binary per amd64 and arm64.
func Supported() bool {
	return runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64")
}

// Detect identifies an Nginx binary with the modules the guard needs.
func Detect(ctx context.Context, path string) (*pb.Capabilities, error) {
	executable, err := exec.LookPath(path)
	if err != nil {
		return &pb.Capabilities{}, err
	}
	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	command := exec.CommandContext(deadline, executable, "-V")
	output := &boundedOutput{limit: diagnosticOutputLimit}
	command.Stdout = output
	command.Stderr = output
	if err := command.Run(); err != nil {
		return &pb.Capabilities{}, err
	}
	text := string(output.Bytes())
	match := versionPattern.FindStringSubmatch(text)
	if match == nil {
		return &pb.Capabilities{}, errors.New("configured core does not identify as nginx")
	}
	arguments := " " + strings.Join(strings.Fields(text), " ") + " "
	for _, module := range requiredModules {
		if !strings.Contains(arguments, " "+module+" ") {
			return &pb.Capabilities{}, errors.New("nginx lacks " + module)
		}
	}
	return &pb.Capabilities{CoreName: CoreName, CoreVersion: match[1]}, nil
}

func (a *Adapter) DetectCapabilities(ctx context.Context) (*pb.Capabilities, error) {
	return Detect(ctx, a.ExecutablePath())
}

// DetectVersion runs the executable's own version command before a downloaded
// core is switched in.
func (a *Adapter) DetectVersion(ctx context.Context, path string) (string, error) {
	capabilities, err := Detect(ctx, path)
	if err != nil {
		return "", err
	}
	return capabilities.CoreVersion, nil
}
