//go:build integration

package integration_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alereyleyva/codock/test/support"
)

const (
	postgresImage = "postgres:16-alpine"
	redisImage    = "redis:7-alpine"
)

func TestTCPProxySpikePreservesBidirectionalForwardingAndHalfClose(t *testing.T) {
	upstream, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = upstream.Close() })

	serverResult := make(chan error, 1)
	go func() {
		connection, acceptErr := upstream.Accept()
		if acceptErr != nil {
			serverResult <- acceptErr
			return
		}
		defer connection.Close()
		if _, writeErr := io.WriteString(connection, "server-ready\n"); writeErr != nil {
			serverResult <- writeErr
			return
		}
		request, readErr := io.ReadAll(connection)
		if readErr != nil {
			serverResult <- readErr
			return
		}
		if _, writeErr := fmt.Fprintf(connection, "after-eof:%s", request); writeErr != nil {
			serverResult <- writeErr
			return
		}
		serverResult <- nil
	}()

	proxy := startSpikeProxy(t, upstream.Addr().String())
	connection := dialTCP(t, proxy.address())
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}

	ready, err := bufio.NewReader(connection).ReadString('\n')
	if err != nil {
		t.Fatalf("read server greeting through proxy: %v", err)
	}
	if ready != "server-ready\n" {
		t.Fatalf("server greeting = %q", ready)
	}
	if _, err := io.WriteString(connection, "client-request"); err != nil {
		t.Fatalf("write client request through proxy: %v", err)
	}
	if err := connection.CloseWrite(); err != nil {
		t.Fatalf("half-close client connection: %v", err)
	}
	response, err := io.ReadAll(connection)
	if err != nil {
		t.Fatalf("read response after client half-close: %v", err)
	}
	if string(response) != "after-eof:client-request" {
		t.Fatalf("response = %q", response)
	}
	if err := <-serverResult; err != nil {
		t.Fatalf("synthetic server: %v", err)
	}
}

func TestTCPProxySpikeForwardsPostgreSQL(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	requireDocker(t, ctx)

	container := startContainer(t, ctx, "postgres", postgresImage, 5432,
		"POSTGRES_HOST_AUTH_METHOD=trust",
		"POSTGRES_DB=postgres",
	)
	upstream := publishedLoopbackEndpoint(t, ctx, container, 5432)
	proxy := startSpikeProxy(t, upstream)

	var result string
	err := retryFor(45*time.Second, func() error {
		var queryErr error
		result, queryErr = postgreSQLQuery(proxy.address(), "SELECT 'codock-postgres'")
		return queryErr
	})
	if err != nil {
		t.Fatalf("query PostgreSQL through proxy: %v\ncontainer logs:\n%s", err, containerLogs(container))
	}
	if result != "codock-postgres" {
		t.Fatalf("PostgreSQL result = %q", result)
	}
	t.Logf("PostgreSQL container target 5432/tcp forwarded from %s through proxy %s", upstream, proxy.address())
}

func TestTCPProxySpikeForwardsRedis(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	requireDocker(t, ctx)

	container := startContainer(t, ctx, "redis", redisImage, 6379)
	upstream := publishedLoopbackEndpoint(t, ctx, container, 6379)
	proxy := startSpikeProxy(t, upstream)

	err := retryFor(30*time.Second, func() error {
		result, commandErr := redisCommand(proxy.address(), "PING")
		if commandErr != nil {
			return commandErr
		}
		if result != "PONG" {
			return fmt.Errorf("PING result = %q", result)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("PING Redis through proxy: %v\ncontainer logs:\n%s", err, containerLogs(container))
	}

	result, err := redisCommand(proxy.address(), "SET", "codock:t032", "codock-redis")
	if err != nil {
		t.Fatalf("SET through proxy: %v", err)
	}
	if result != "OK" {
		t.Fatalf("SET result = %q", result)
	}
	result, err = redisCommand(proxy.address(), "GET", "codock:t032")
	if err != nil {
		t.Fatalf("GET through proxy: %v", err)
	}
	if result != "codock-redis" {
		t.Fatalf("GET result = %q", result)
	}
	t.Logf("Redis container target 6379/tcp forwarded from %s through proxy %s", upstream, proxy.address())
}

type spikeProxy struct {
	listener    net.Listener
	upstream    string
	connections sync.Map
	waitGroup   sync.WaitGroup
	closeOnce   sync.Once
}

func startSpikeProxy(t *testing.T, upstream string) *spikeProxy {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	proxy := &spikeProxy{listener: listener, upstream: upstream}
	proxy.waitGroup.Add(1)
	go proxy.serve()
	t.Cleanup(proxy.close)
	return proxy
}

func (proxy *spikeProxy) address() string {
	return proxy.listener.Addr().String()
}

func (proxy *spikeProxy) serve() {
	defer proxy.waitGroup.Done()
	for {
		downstream, err := proxy.listener.Accept()
		if err != nil {
			return
		}
		proxy.connections.Store(downstream, struct{}{})
		proxy.waitGroup.Add(1)
		go proxy.forward(downstream)
	}
}

func (proxy *spikeProxy) forward(downstream net.Conn) {
	defer proxy.waitGroup.Done()
	defer proxy.connections.Delete(downstream)
	defer downstream.Close()

	upstream, err := net.DialTimeout("tcp", proxy.upstream, 2*time.Second)
	if err != nil {
		return
	}
	proxy.connections.Store(upstream, struct{}{})
	defer proxy.connections.Delete(upstream)
	defer upstream.Close()

	var copies sync.WaitGroup
	copies.Add(2)
	go copyAndCloseWrite(&copies, upstream, downstream)
	go copyAndCloseWrite(&copies, downstream, upstream)
	copies.Wait()
}

func copyAndCloseWrite(waitGroup *sync.WaitGroup, destination, source net.Conn) {
	defer waitGroup.Done()
	_, _ = io.Copy(destination, source)
	if connection, ok := destination.(interface{ CloseWrite() error }); ok {
		_ = connection.CloseWrite()
	}
}

func (proxy *spikeProxy) close() {
	proxy.closeOnce.Do(func() {
		_ = proxy.listener.Close()
		proxy.connections.Range(func(connection, _ any) bool {
			_ = connection.(net.Conn).Close()
			return true
		})
		proxy.waitGroup.Wait()
	})
}

func requireDocker(t *testing.T, ctx context.Context) {
	t.Helper()
	if err := support.RequireDocker(ctx); err != nil {
		t.Fatal(err)
	}
}

func startContainer(t *testing.T, ctx context.Context, service, image string, targetPort int, environment ...string) string {
	t.Helper()
	name := fmt.Sprintf("codock-t032-%s-%d-%d", service, os.Getpid(), time.Now().UnixNano())
	arguments := []string{
		"run", "--detach",
		"--name", name,
		"--publish", fmt.Sprintf("127.0.0.1::%d", targetPort),
	}
	for _, variable := range environment {
		arguments = append(arguments, "--env", variable)
	}
	arguments = append(arguments, image)
	output, err := exec.CommandContext(ctx, "docker", arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("start %s container: %v: %s", service, err, output)
	}
	outputFields := strings.Fields(string(output))
	if len(outputFields) == 0 {
		t.Fatalf("start %s container returned an empty ID", service)
	}
	container := outputFields[len(outputFields)-1]
	t.Cleanup(func() {
		deadline := time.Now().Add(10 * time.Second)
		var lastResult string
		for time.Now().Before(deadline) {
			cleanupContext, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			output, err := exec.CommandContext(cleanupContext, "docker", "rm", "--force", container).CombinedOutput()
			cancel()
			if err == nil {
				return
			}
			lastResult = fmt.Sprintf("%v: %s", err, output)
			time.Sleep(100 * time.Millisecond)
		}
		t.Errorf("remove %s container: %s", service, lastResult)
	})
	return container
}

func publishedLoopbackEndpoint(t *testing.T, ctx context.Context, container string, targetPort int) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var lastResult string
	for time.Now().Before(deadline) && ctx.Err() == nil {
		output, err := exec.CommandContext(ctx, "docker", "port", container, fmt.Sprintf("%d/tcp", targetPort)).CombinedOutput()
		lastResult = fmt.Sprintf("%v: %s", err, output)
		if err == nil {
			for _, endpoint := range strings.Fields(string(output)) {
				host, port, splitErr := net.SplitHostPort(endpoint)
				if splitErr == nil && host == "127.0.0.1" && port != "" {
					return net.JoinHostPort(host, port)
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("container port %d/tcp is not published on loopback: %s", targetPort, lastResult)
	return ""
}

func containerLogs(container string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "docker", "logs", container).CombinedOutput()
	if err != nil {
		return fmt.Sprintf("docker logs failed: %v: %s", err, output)
	}
	return string(output)
}

func retryFor(timeout time.Duration, operation func() error) error {
	deadline := time.Now().Add(timeout)
	var lastError error
	for time.Now().Before(deadline) {
		if err := operation(); err == nil {
			return nil
		} else {
			lastError = err
		}
		time.Sleep(200 * time.Millisecond)
	}
	return lastError
}

func dialTCP(t *testing.T, address string) *net.TCPConn {
	t.Helper()
	connection, err := net.DialTCP("tcp4", nil, tcpAddress(t, address))
	if err != nil {
		t.Fatal(err)
	}
	return connection
}

func tcpAddress(t *testing.T, address string) *net.TCPAddr {
	t.Helper()
	resolved, err := net.ResolveTCPAddr("tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func postgreSQLQuery(address, query string) (string, error) {
	connection, err := net.DialTimeout("tcp", address, 2*time.Second)
	if err != nil {
		return "", err
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return "", err
	}

	startupParameters := []byte("user\x00postgres\x00database\x00postgres\x00application_name\x00codock-t032\x00\x00")
	startup := bytes.NewBuffer(nil)
	_ = binary.Write(startup, binary.BigEndian, int32(8+len(startupParameters)))
	_ = binary.Write(startup, binary.BigEndian, int32(196608))
	_, _ = startup.Write(startupParameters)
	if err := writeAll(connection, startup.Bytes()); err != nil {
		return "", err
	}
	if err := readPostgreSQLStartup(connection); err != nil {
		return "", err
	}

	queryPayload := append([]byte(query), 0)
	message := bytes.NewBuffer([]byte{'Q'})
	_ = binary.Write(message, binary.BigEndian, int32(4+len(queryPayload)))
	_, _ = message.Write(queryPayload)
	if err := writeAll(connection, message.Bytes()); err != nil {
		return "", err
	}
	return readPostgreSQLResult(connection)
}

func readPostgreSQLStartup(reader io.Reader) error {
	for {
		messageType, payload, err := readPostgreSQLMessage(reader)
		if err != nil {
			return err
		}
		switch messageType {
		case 'R':
			if len(payload) < 4 || binary.BigEndian.Uint32(payload[:4]) != 0 {
				return fmt.Errorf("PostgreSQL requested unsupported authentication: %x", payload)
			}
		case 'E':
			return fmt.Errorf("PostgreSQL startup error: %s", postgreSQLError(payload))
		case 'Z':
			return nil
		}
	}
}

func readPostgreSQLResult(reader io.Reader) (string, error) {
	var result string
	for {
		messageType, payload, err := readPostgreSQLMessage(reader)
		if err != nil {
			return "", err
		}
		switch messageType {
		case 'D':
			result, err = firstPostgreSQLColumn(payload)
			if err != nil {
				return "", err
			}
		case 'E':
			return "", fmt.Errorf("PostgreSQL query error: %s", postgreSQLError(payload))
		case 'Z':
			return result, nil
		}
	}
}

func readPostgreSQLMessage(reader io.Reader) (byte, []byte, error) {
	header := make([]byte, 5)
	if _, err := io.ReadFull(reader, header); err != nil {
		return 0, nil, err
	}
	length := int(binary.BigEndian.Uint32(header[1:]))
	if length < 4 || length > 1<<20 {
		return 0, nil, fmt.Errorf("invalid PostgreSQL message length %d", length)
	}
	payload := make([]byte, length-4)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return 0, nil, err
	}
	return header[0], payload, nil
}

func firstPostgreSQLColumn(payload []byte) (string, error) {
	reader := bytes.NewReader(payload)
	var columns uint16
	if err := binary.Read(reader, binary.BigEndian, &columns); err != nil {
		return "", err
	}
	if columns == 0 {
		return "", errors.New("PostgreSQL DataRow has no columns")
	}
	var length int32
	if err := binary.Read(reader, binary.BigEndian, &length); err != nil {
		return "", err
	}
	if length < 0 || int64(length) > int64(reader.Len()) {
		return "", fmt.Errorf("invalid PostgreSQL column length %d", length)
	}
	value := make([]byte, length)
	if _, err := io.ReadFull(reader, value); err != nil {
		return "", err
	}
	return string(value), nil
}

func postgreSQLError(payload []byte) string {
	fields := bytes.Split(payload, []byte{0})
	messages := make([]string, 0, len(fields))
	for _, field := range fields {
		if len(field) > 1 {
			messages = append(messages, string(field[1:]))
		}
	}
	return strings.Join(messages, ": ")
}

func redisCommand(address string, arguments ...string) (string, error) {
	connection, err := net.DialTimeout("tcp", address, 2*time.Second)
	if err != nil {
		return "", err
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return "", err
	}

	request := bytes.NewBufferString("*" + strconv.Itoa(len(arguments)) + "\r\n")
	for _, argument := range arguments {
		_, _ = fmt.Fprintf(request, "$%d\r\n%s\r\n", len(argument), argument)
	}
	if err := writeAll(connection, request.Bytes()); err != nil {
		return "", err
	}
	return readRedisResponse(bufio.NewReader(connection))
}

func readRedisResponse(reader *bufio.Reader) (string, error) {
	prefix, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	line, err := reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	switch prefix {
	case '+':
		return line, nil
	case '-':
		return "", errors.New(line)
	case '$':
		length, err := strconv.Atoi(line)
		if err != nil || length < 0 {
			return "", fmt.Errorf("invalid Redis bulk length %q", line)
		}
		payload := make([]byte, length+2)
		if _, err := io.ReadFull(reader, payload); err != nil {
			return "", err
		}
		if string(payload[length:]) != "\r\n" {
			return "", errors.New("invalid Redis bulk terminator")
		}
		return string(payload[:length]), nil
	default:
		return "", fmt.Errorf("unsupported Redis response prefix %q", prefix)
	}
}

func writeAll(writer io.Writer, payload []byte) error {
	_, err := io.Copy(writer, bytes.NewReader(payload))
	return err
}
