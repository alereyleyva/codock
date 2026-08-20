//go:build integration

package integration_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/compose"
	"github.com/alereyleyva/codock/internal/daemon"
	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/hosthelper"
	"github.com/alereyleyva/codock/internal/state"
)

const (
	securitySubprocessAction = "CODOCK_SECURITY_SUBPROCESS_ACTION"
	securitySubprocessPath   = "CODOCK_SECURITY_SUBPROCESS_PATH"
	securitySubprocessRoute  = "CODOCK_SECURITY_SUBPROCESS_ROUTE"
	securitySubprocessBody   = "CODOCK_SECURITY_SUBPROCESS_BODY"
)

func TestLocalUserSecuritySocketStateHelperReceiptAndArtifactPermissions(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "cd-user-security-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })

	stateRoot := filepath.Join(root, "state")
	if err := os.Mkdir(stateRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	databasePath := filepath.Join(stateRoot, "codock.db")
	store, err := state.Open(context.Background(), databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	assertMode(t, stateRoot, 0o700)
	assertMode(t, databasePath, 0o600)
	assertMode(t, databasePath+".lock", 0o600)

	artifactPath := filepath.Join(stateRoot, "generated", "environment", "compose.override.yaml")
	recorder := &securityArtifactRecorder{}
	artifact, err := compose.WriteOverride(context.Background(), compose.GeneratedOverride{Content: []byte("services: {}\n")}, compose.ArtifactOptions{
		ID: "security-artifact", EnvironmentID: "security-environment", Path: artifactPath, Generation: 1, CreatedAt: time.Now().UTC(),
	}, recorder)
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Path != artifactPath || recorder.artifact.Path != artifactPath {
		t.Fatalf("generated artifact = %+v, recorded = %+v", artifact, recorder.artifact)
	}
	assertMode(t, filepath.Dir(artifactPath), 0o700)
	assertMode(t, artifactPath, 0o600)

	runtimeRoot := filepath.Join(root, "runtime")
	if err := os.Mkdir(runtimeRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	daemonSocket := filepath.Join(runtimeRoot, "codock.sock")
	daemonServer, err := daemon.NewServer(daemon.ServerOptions{
		SocketPath: daemonSocket, AuthorizedUID: os.Getuid(), BuildInfo: daemon.BuildInfo{Version: "integration", ProtocolMin: 1, ProtocolMax: 1}, InstallationID: "01JLOCALSECURITY",
	})
	if err != nil {
		t.Fatal(err)
	}
	daemonErrors := make(chan error, 1)
	go func() { daemonErrors <- daemonServer.Serve() }()
	defer func() {
		_ = daemonServer.Close()
		if err := <-daemonErrors; err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			t.Errorf("daemon Serve() error = %v", err)
		}
	}()
	assertMode(t, runtimeRoot, 0o700)
	assertMode(t, daemonSocket, 0o600)

	helperRoot := filepath.Join(root, "helper")
	if err := os.Mkdir(helperRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	hostsPath := filepath.Join(helperRoot, "hosts")
	if err := os.WriteFile(hostsPath, []byte("127.0.0.1 localhost\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	helperSocket := filepath.Join(helperRoot, "helper.sock")
	helperReceipt := filepath.Join(helperRoot, "receipts.json")
	_, stopHelper := startSpikeHostHelper(t, hosthelper.ServerOptions{
		SocketPath: helperSocket, HostsPath: hostsPath, ReceiptPath: helperReceipt,
		InstallationID: hostHelperSpikeInstallationID, AuthorizedUID: os.Getuid(), LoopbackCIDR: netip.MustParsePrefix("127.80.0.0/16"), CommandRunner: spikeCommandRunner{},
	})
	defer stopHelper()
	assertMode(t, helperSocket, 0o600)
	assertMode(t, helperReceipt, 0o600)

	daemonBody := `{"cli_version":"integration","protocol_min":1,"protocol_max":1}`
	helperBody := `{"installation_id":"01JHOSTHELPERSPIKE","generation":0,"records":[]}`
	for name, test := range map[string]struct {
		path  string
		route string
		body  string
	}{
		"daemon API": {path: daemonSocket, route: "/daemon/info", body: daemonBody},
		"helper API": {path: helperSocket, route: "/v1/hosts/reconcile", body: helperBody},
	} {
		t.Run(name+" owner access", func(t *testing.T) {
			status, err := runSecurityAPISubprocess(-1, test.path, test.route, test.body)
			if err != nil {
				t.Fatal(err)
			}
			if status != http.StatusOK {
				t.Fatalf("owner status = %d", status)
			}
		})
	}

	if os.Geteuid() != 0 {
		t.Log("cross-UID subprocess checks require a root test process; owner modes and subprocess API access were verified")
		return
	}
	const otherUID = 65534
	for name, path := range map[string]string{
		"state file":         databasePath,
		"helper receipt":     helperReceipt,
		"generated artifact": artifactPath,
	} {
		t.Run(name+" cross-account denial", func(t *testing.T) {
			if _, err := runSecuritySubprocess(otherUID, "read", path, "", ""); err == nil {
				t.Fatalf("UID %d read %s", otherUID, path)
			}
		})
	}
	t.Run("daemon socket cross-account denial", func(t *testing.T) {
		if _, err := runSecuritySubprocess(otherUID, "api", daemonSocket, "/daemon/info", daemonBody); err == nil {
			t.Fatalf("UID %d reached private daemon socket", otherUID)
		}
	})
	t.Run("helper socket cross-account denial", func(t *testing.T) {
		if _, err := runSecuritySubprocess(otherUID, "api", helperSocket, "/v1/hosts/reconcile", helperBody); err == nil {
			t.Fatalf("UID %d reached private helper socket", otherUID)
		}
	})

	if err := os.Chmod(runtimeRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(daemonSocket, 0o666); err != nil {
		t.Fatal(err)
	}
	status, err := runSecurityAPISubprocess(otherUID, daemonSocket, "/daemon/info", daemonBody)
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusUnauthorized {
		t.Fatalf("cross-account daemon peer status = %d", status)
	}
	if err := os.Chmod(runtimeRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(daemonSocket, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(helperSocket, 0o666); err != nil {
		t.Fatal(err)
	}
	status, err = runSecurityAPISubprocess(otherUID, helperSocket, "/v1/hosts/reconcile", helperBody)
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusUnauthorized {
		t.Fatalf("cross-account helper peer status = %d", status)
	}
	if err := os.Chmod(helperSocket, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLocalUserSecuritySubprocess(t *testing.T) {
	action := os.Getenv(securitySubprocessAction)
	if action == "" {
		t.Skip("subprocess entry point")
	}
	path := os.Getenv(securitySubprocessPath)
	switch action {
	case "read":
		if _, err := os.ReadFile(path); err != nil {
			t.Fatal(err)
		}
	case "api":
		status, err := requestUnixAPI(path, os.Getenv(securitySubprocessRoute), os.Getenv(securitySubprocessBody))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println(status)
	default:
		t.Fatalf("unknown subprocess action %q", action)
	}
}

func runSecurityAPISubprocess(uid int, socketPath, route, body string) (int, error) {
	output, err := runSecuritySubprocess(uid, "api", socketPath, route, body)
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(output), "\n") {
		status, parseErr := strconv.Atoi(strings.TrimSpace(line))
		if parseErr == nil {
			return status, nil
		}
	}
	return 0, fmt.Errorf("security subprocess did not report an HTTP status: %s", output)
}

func runSecuritySubprocess(uid int, action, path, route, body string) ([]byte, error) {
	command := exec.Command(os.Args[0], "-test.run=^TestLocalUserSecuritySubprocess$")
	command.Env = append(os.Environ(),
		securitySubprocessAction+"="+action,
		securitySubprocessPath+"="+path,
		securitySubprocessRoute+"="+route,
		securitySubprocessBody+"="+body,
	)
	if uid >= 0 {
		command.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid), NoSetGroups: true}}
	}
	return command.CombinedOutput()
}

func requestUnixAPI(socketPath, route, body string) (int, error) {
	connection, err := net.DialTimeout("unix", socketPath, 2*time.Second)
	if err != nil {
		return 0, err
	}
	defer connection.Close()
	request := "POST " + route + " HTTP/1.1\r\nHost: codock\r\nContent-Type: application/json\r\nContent-Length: " + strconv.Itoa(len(body)) + "\r\nConnection: close\r\n\r\n" + body
	if _, err := connection.Write([]byte(request)); err != nil {
		return 0, err
	}
	response, err := http.ReadResponse(bufio.NewReader(connection), nil)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	return response.StatusCode, nil
}

type securityArtifactRecorder struct {
	artifact domain.GeneratedArtifact
}

func (recorder *securityArtifactRecorder) CreateGeneratedArtifact(_ context.Context, artifact domain.GeneratedArtifact) error {
	recorder.artifact = artifact
	return nil
}

var _ compose.ArtifactRecorder = (*securityArtifactRecorder)(nil)
