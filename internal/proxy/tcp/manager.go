package tcp

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
)

var (
	ErrInvalidID       = errors.New("TCP proxy ID is required")
	ErrInvalidListener = errors.New("TCP proxy listener is required")
	ErrInvalidUpstream = errors.New("TCP proxy upstream is required")
	ErrManagerClosed   = errors.New("TCP proxy manager is closed")
	ErrProxyClosed     = errors.New("TCP proxy is closed")
	ErrProxyExists     = errors.New("TCP proxy already exists")
	ErrProxyNotFound   = errors.New("TCP proxy was not found")
)

type Manager struct {
	mu        sync.Mutex
	proxies   map[string]*Proxy
	report    func(string, error)
	closed    bool
	waitGroup sync.WaitGroup
}

func NewManager(reporters ...func(string, error)) *Manager {
	manager := &Manager{proxies: make(map[string]*Proxy)}
	if len(reporters) > 0 {
		manager.report = reporters[0]
	}
	return manager
}

func (manager *Manager) Add(ctx context.Context, id string, listener net.Listener, upstream string) error {
	if strings.TrimSpace(id) == "" {
		return ErrInvalidID
	}
	if ctx == nil {
		return errors.New("TCP proxy context is required")
	}
	if listener == nil {
		return ErrInvalidListener
	}
	if strings.TrimSpace(upstream) == "" {
		return ErrInvalidUpstream
	}

	manager.mu.Lock()
	if manager.closed {
		manager.mu.Unlock()
		return ErrManagerClosed
	}
	if _, exists := manager.proxies[id]; exists {
		manager.mu.Unlock()
		return ErrProxyExists
	}
	proxy := newProxy(ctx, listener, upstream, func(err error) { manager.reportError(id, err) })
	manager.proxies[id] = proxy
	manager.waitGroup.Add(1)
	manager.mu.Unlock()

	go manager.run(id, proxy)
	return nil
}

func (manager *Manager) SetUpstream(id, upstream string) error {
	manager.mu.Lock()
	proxy, exists := manager.proxies[id]
	manager.mu.Unlock()
	if !exists {
		return ErrProxyNotFound
	}
	return proxy.SetUpstream(upstream)
}

func (manager *Manager) Remove(id string) error {
	manager.mu.Lock()
	proxy, exists := manager.proxies[id]
	if exists {
		delete(manager.proxies, id)
	}
	manager.mu.Unlock()
	if !exists {
		return ErrProxyNotFound
	}
	return proxy.Close()
}

func (manager *Manager) Close() error {
	manager.mu.Lock()
	if manager.closed {
		manager.mu.Unlock()
		manager.waitGroup.Wait()
		return nil
	}
	manager.closed = true
	proxies := make([]*Proxy, 0, len(manager.proxies))
	for id, proxy := range manager.proxies {
		proxies = append(proxies, proxy)
		delete(manager.proxies, id)
	}
	manager.mu.Unlock()

	for _, proxy := range proxies {
		_ = proxy.Close()
	}
	manager.waitGroup.Wait()
	return nil
}

func (manager *Manager) Health(context.Context) error {
	if manager == nil {
		return ErrManagerClosed
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.closed {
		return ErrManagerClosed
	}
	return nil
}

func (manager *Manager) run(id string, proxy *Proxy) {
	defer manager.waitGroup.Done()
	if err := proxy.serve(); err != nil {
		manager.reportError(id, err)
	}
	manager.mu.Lock()
	if manager.proxies[id] == proxy {
		delete(manager.proxies, id)
	}
	manager.mu.Unlock()
}

func (manager *Manager) reportError(id string, err error) {
	if manager.report != nil && err != nil {
		manager.report(id, err)
	}
}
