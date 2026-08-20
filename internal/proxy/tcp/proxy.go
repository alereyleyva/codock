package tcp

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
)

type Proxy struct {
	listener    net.Listener
	context     context.Context
	cancel      context.CancelFunc
	mu          sync.Mutex
	upstream    string
	connections map[net.Conn]struct{}
	report      func(error)
	closing     bool
	closeOnce   sync.Once
	waitGroup   sync.WaitGroup
}

func newProxy(ctx context.Context, listener net.Listener, upstream string, report func(error)) *Proxy {
	ctx, cancel := context.WithCancel(ctx)
	return &Proxy{
		listener:    listener,
		context:     ctx,
		cancel:      cancel,
		upstream:    upstream,
		connections: make(map[net.Conn]struct{}),
		report:      report,
	}
}

func (proxy *Proxy) serve() error {
	stopCancellation := context.AfterFunc(proxy.context, func() {
		_ = proxy.Close()
	})
	defer stopCancellation()
	defer proxy.Close()

	for {
		downstream, err := proxy.listener.Accept()
		if err != nil {
			proxy.mu.Lock()
			closing := proxy.closing
			proxy.mu.Unlock()
			if closing || proxy.context.Err() != nil {
				return nil
			}
			return fmt.Errorf("accept TCP connection: %w", err)
		}
		if !proxy.startForwarding(downstream) {
			return nil
		}
	}
}

func (proxy *Proxy) SetUpstream(upstream string) error {
	if strings.TrimSpace(upstream) == "" {
		return ErrInvalidUpstream
	}
	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	if proxy.closing {
		return ErrProxyClosed
	}
	proxy.upstream = upstream
	return nil
}

func (proxy *Proxy) Close() error {
	proxy.closeOnce.Do(func() {
		proxy.mu.Lock()
		proxy.closing = true
		if proxy.cancel != nil {
			proxy.cancel()
		}
		_ = proxy.listener.Close()
		connections := make([]net.Conn, 0, len(proxy.connections))
		for connection := range proxy.connections {
			connections = append(connections, connection)
		}
		proxy.mu.Unlock()

		for _, connection := range connections {
			_ = connection.Close()
		}
		proxy.waitGroup.Wait()
	})
	return nil
}

func (proxy *Proxy) startForwarding(downstream net.Conn) bool {
	proxy.mu.Lock()
	if proxy.closing {
		proxy.mu.Unlock()
		_ = downstream.Close()
		return false
	}
	upstreamAddress := proxy.upstream
	proxy.connections[downstream] = struct{}{}
	proxy.waitGroup.Add(1)
	proxy.mu.Unlock()

	go proxy.forward(downstream, upstreamAddress)
	return true
}

func (proxy *Proxy) forward(downstream net.Conn, upstreamAddress string) {
	defer proxy.waitGroup.Done()
	defer proxy.untrackAndClose(downstream)

	upstream, err := (&net.Dialer{}).DialContext(proxy.context, "tcp", upstreamAddress)
	if err != nil {
		if proxy.report != nil {
			proxy.report(fmt.Errorf("dial TCP upstream %s: %w", upstreamAddress, err))
		}
		return
	}
	if !proxy.track(upstream) {
		_ = upstream.Close()
		return
	}
	defer proxy.untrackAndClose(upstream)

	results := make(chan error, 2)
	go copyStream(results, upstream, downstream)
	go copyStream(results, downstream, upstream)

	if err := <-results; err != nil {
		proxy.reportForwardingError(upstreamAddress, err)
		_ = downstream.Close()
		_ = upstream.Close()
	}
	if err := <-results; err != nil {
		proxy.reportForwardingError(upstreamAddress, err)
		_ = downstream.Close()
		_ = upstream.Close()
	}
}

func (proxy *Proxy) reportForwardingError(upstreamAddress string, err error) {
	if proxy.report != nil {
		proxy.report(fmt.Errorf("forward TCP stream through %s: %w", upstreamAddress, err))
	}
}

func (proxy *Proxy) track(connection net.Conn) bool {
	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	if proxy.closing {
		return false
	}
	proxy.connections[connection] = struct{}{}
	return true
}

func (proxy *Proxy) untrackAndClose(connection net.Conn) {
	proxy.mu.Lock()
	delete(proxy.connections, connection)
	proxy.mu.Unlock()
	_ = connection.Close()
}

func copyStream(results chan<- error, destination, source net.Conn) {
	_, err := io.Copy(destination, source)
	if err == nil {
		if closeWriter, ok := destination.(interface{ CloseWrite() error }); ok {
			err = closeWriter.CloseWrite()
		}
	}
	results <- err
}
