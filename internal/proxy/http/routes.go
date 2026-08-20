package http

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp/reverseproxy"
	"github.com/caddyserver/caddy/v2/modules/filestorage"
)

type Route struct {
	Hostname string
	Upstream netip.AddrPort
}

func normalizeRoutes(routes []Route) ([]Route, error) {
	normalized := make([]Route, len(routes))
	seen := make(map[string]struct{}, len(routes))
	for index, route := range routes {
		hostname := strings.ToLower(route.Hostname)
		if !validHostname(hostname) {
			return nil, fmt.Errorf("route %d hostname %q is not a valid exact hostname", index, route.Hostname)
		}
		if _, exists := seen[hostname]; exists {
			return nil, fmt.Errorf("duplicate HTTP route for hostname %q", hostname)
		}
		if !route.Upstream.IsValid() || !route.Upstream.Addr().Is4() || !route.Upstream.Addr().IsLoopback() || route.Upstream.Port() == 0 {
			return nil, fmt.Errorf("route %q upstream must be an IPv4 loopback address with a port", hostname)
		}
		seen[hostname] = struct{}{}
		normalized[index] = Route{Hostname: hostname, Upstream: route.Upstream}
	}
	sort.Slice(normalized, func(left, right int) bool {
		return normalized[left].Hostname < normalized[right].Hostname
	})
	return normalized, nil
}

func validHostname(hostname string) bool {
	if hostname == "" || len(hostname) > 253 || strings.ContainsAny(hostname, "*: ") {
		return false
	}
	for _, label := range strings.Split(hostname, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, character := range label {
			if (character < 'a' || character > 'z') && (character < '0' || character > '9') && character != '-' {
				return false
			}
		}
	}
	return true
}

func gatewayConfig(options Options, routes []Route, adminEnabled bool, trackerID string) *caddy.Config {
	persistConfig := false
	admin := &caddy.AdminConfig{
		Disabled: !adminEnabled,
		Config:   &caddy.ConfigSettings{Persist: &persistConfig},
	}
	if adminEnabled {
		admin.Listen = "unix/" + options.AdminSocketPath + "|0600"
	}

	httpApp := caddyhttp.App{
		GracePeriod: caddy.Duration(options.GracePeriod),
		Servers: map[string]*caddyhttp.Server{
			"gateway": {
				Listen:    []string{transferredListenerNetwork + "/" + options.ListenAddress},
				Protocols: []string{"h1"},
				Routes:    caddyRoutes(routes, trackerID),
				AutoHTTPS: &caddyhttp.AutoHTTPSConfig{Disabled: true},
			},
		},
	}
	return &caddy.Config{
		Admin:      admin,
		StorageRaw: caddyconfig.JSONModuleObject(filestorage.FileStorage{Root: options.StoragePath}, "module", "file_system", nil),
		AppsRaw: caddy.ModuleMap{
			"http": caddyconfig.JSON(httpApp, nil),
		},
	}
}

func caddyRoutes(routes []Route, trackerID string) caddyhttp.RouteList {
	configured := make(caddyhttp.RouteList, 0, len(routes)+1)
	for _, route := range routes {
		handler := reverseproxy.Handler{
			Upstreams: reverseproxy.UpstreamPool{
				&reverseproxy.Upstream{Dial: route.Upstream.String()},
			},
			FlushInterval: caddy.Duration(-1),
		}
		configured = append(configured, caddyhttp.Route{
			MatcherSetsRaw: caddyhttp.RawMatcherSets{{
				"host": caddyconfig.JSON(caddyhttp.MatchHost{route.Hostname}, nil),
			}},
			HandlersRaw: []json.RawMessage{
				caddyconfig.JSONModuleObject(requestTrackingHandler{TrackerID: trackerID}, "handler", "codock_request_tracker", nil),
				caddyconfig.JSONModuleObject(handler, "handler", "reverse_proxy", nil),
			},
			Terminal: true,
		})
	}
	configured = append(configured, caddyhttp.Route{
		HandlersRaw: []json.RawMessage{
			caddyconfig.JSONModuleObject(
				caddyhttp.StaticResponse{StatusCode: "404", Body: "unmatched host"},
				"handler",
				"static_response",
				nil,
			),
		},
		Terminal: true,
	})
	return configured
}

func validateGracePeriod(gracePeriod time.Duration) error {
	if gracePeriod < 0 {
		return errors.New("HTTP gateway grace period must not be negative")
	}
	return nil
}
