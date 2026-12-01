package nginx

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"proxycontrol/pkg/contracts/desiredstate"
)

func realBinary(t *testing.T) string {
	t.Helper()
	binary := os.Getenv("NGINX_BINARY")
	if binary == "" {
		t.Skip("NGINX_BINARY is unset")
	}
	return binary
}

// tlsSite serves TLS 1.3 handshakes on address ("127.0.0.1:0" for any port)
// and returns the bound address.
func tlsSite(t *testing.T, address string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ok.test"}, DNSNames: []string{"ok.test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := tls.Listen("tcp", address, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				connection.SetDeadline(time.Now().Add(5 * time.Second))
				_ = connection.(*tls.Conn).Handshake()
			}()
		}
	}()
	return listener.Addr().String()
}

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

// startGuard applies a guard with the given routes and returns the adapter and
// its port. Targets are IP literals, so the resolver is never queried.
func startGuard(t *testing.T, routes []desiredstate.GuardRoute, interval time.Duration) (*Adapter, int) {
	t.Helper()
	binary := realBinary(t)
	directory := t.TempDir()
	resolv := filepath.Join(directory, "resolv.conf")
	if err := os.WriteFile(resolv, []byte("nameserver 127.0.0.1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	previous := resolvConfPath
	resolvConfPath = resolv
	t.Cleanup(func() { resolvConfPath = previous })
	adapter := &Adapter{Path: binary, Directory: filepath.Join(directory, "runtime"), NodeID: "node-nginx", probeInterval: interval}
	t.Cleanup(func() { adapter.Close() })
	port := freePort(t)
	adapter.SetGuard(routes, port)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rendered, err := adapter.Render(ctx, desiredstate.State{NodeID: "node-nginx", Revision: 1})
	if err != nil {
		t.Fatal(err)
	}
	if result, err := adapter.Apply(ctx, rendered); err != nil || !result.Success {
		diagnostic, _ := adapter.log.tail()
		t.Fatalf("%+v %v %q", result, err, diagnostic)
	}
	return adapter, port
}

func handshake(port int, serverName string) error {
	connection, err := net.DialTimeout("tcp", guardAddress(port), 3*time.Second)
	if err != nil {
		return err
	}
	client := tls.Client(connection, &tls.Config{ServerName: serverName, InsecureSkipVerify: true, MinVersion: tls.VersionTLS13})
	defer client.Close()
	client.SetDeadline(time.Now().Add(5 * time.Second))
	return client.Handshake()
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRealGuardForwardsWhitelistedAndRejectsOthers(t *testing.T) {
	site := tlsSite(t, "127.0.0.1:0")
	// "default" is also a map parameter name; escaped, it is one more
	// whitelisted name and the reject listener stays the default route.
	_, port := startGuard(t, []desiredstate.GuardRoute{{ServerName: "default", Target: site}, {ServerName: "ok.test", Target: site}}, 0)
	if err := handshake(port, "ok.test"); err != nil {
		t.Fatalf("whitelisted SNI was not passed through: %v", err)
	}
	if err := handshake(port, "default"); err != nil {
		t.Fatalf("whitelisted SNI spelled like a map parameter was not passed through: %v", err)
	}
	// A refused name gets a TLS alert, not a silent close after the ClientHello.
	err := handshake(port, "bad.test")
	if !remoteAlert(err) {
		t.Fatalf("non-whitelisted SNI: %v, want a TLS alert", err)
	}
}

func TestUpstreamFailureKeepsCoreHealthy(t *testing.T) {
	closed := net.JoinHostPort("127.0.0.1", strconv.Itoa(freePort(t)))
	adapter, _ := startGuard(t, []desiredstate.GuardRoute{{ServerName: "ok.test", Target: closed}}, 100*time.Millisecond)
	waitFor(t, "an upstream failure", func() bool {
		targets := adapter.GuardTargets()
		return len(targets) == 1 && targets[0].ConsecutiveFailures >= 1 && targets[0].LastError != ""
	})
	health, err := adapter.Health(context.Background())
	if err != nil || !health.Healthy {
		t.Fatalf("an unreachable upstream made the guard unhealthy: %+v %v", health, err)
	}
}

func TestRejectProbeFailureIsUnhealthy(t *testing.T) {
	site := tlsSite(t, "127.0.0.1:0")
	adapter, port := startGuard(t, []desiredstate.GuardRoute{{ServerName: "ok.test", Target: site}}, 0)
	// A guard whose default passes every name to the upstream is broken: the
	// settle gate must refuse it and keep the previous revision running.
	config, err := decodeNative(adapter.current.Data)
	if err != nil {
		t.Fatal(err)
	}
	broken := config
	broken.Config = strings.Replace(config.Config, "default unix:", "default "+site+"; #", 1)
	rendered := adapter.current
	rendered.Revision = 2
	rendered.Data = mustNative(t, broken)
	result, err := adapter.Apply(context.Background(), rendered)
	if err == nil || result.Success || !strings.Contains(err.Error(), "accepted a non-whitelisted server name") {
		t.Fatalf("a guard passing every name was accepted: %+v %v", result, err)
	}
	if !result.RolledBack {
		t.Fatalf("previous guard not restored: %+v", result)
	}
	if err := guardHealth(context.Background(), port); err != nil {
		t.Fatalf("restored guard unhealthy: %v", err)
	}
}

func TestUpstreamRecoveryResetsFailures(t *testing.T) {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(freePort(t)))
	adapter, _ := startGuard(t, []desiredstate.GuardRoute{{ServerName: "ok.test", Target: address}}, 100*time.Millisecond)
	waitFor(t, "an upstream failure", func() bool {
		targets := adapter.GuardTargets()
		return len(targets) == 1 && targets[0].ConsecutiveFailures >= 1
	})
	tlsSite(t, address)
	waitFor(t, "the upstream recovery", func() bool {
		targets := adapter.GuardTargets()
		return len(targets) == 1 && targets[0].ConsecutiveFailures == 0 && targets[0].LatencyMs > 0 && targets[0].LastError == ""
	})
}

func mustNative(t *testing.T, config nativeConfig) []byte {
	t.Helper()
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
