package server

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
)

var nasUpstreamURL atomic.Pointer[string]

// SetNASURL configures an optional upstream URL (e.g. http://198.51.100.50:9999)
// for transparent same-origin reverse proxying of UGOS Pro NAS routes (/desktop/,
// /ugreen/, and installed NAS web apps) under the gateway origin.
func SetNASURL(raw string) {
	trimmed := strings.TrimSpace(raw)
	nasUpstreamURL.Store(&trimmed)
}

func activeNASURL() string {
	if p := nasUpstreamURL.Load(); p != nil {
		return *p
	}
	return ""
}

// isReservedGatewayPrefix reports whether path belongs to llama-swap's own
// namespaces and must never fall through to the NAS reverse proxy.
func isReservedGatewayPrefix(path string) bool {
	for _, prefix := range []string{"/api/", "/v1/", "/v/", "/ui/", "/upstream/", "/logs/", "/harness/", "/comfyui/", "/audiocpp/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func newNASProxyHandler(rawTarget string) http.Handler {
	target, err := url.Parse(rawTarget)
	if err != nil || target.Scheme == "" || target.Host == "" {
		return nil
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origHost := req.Host
		origDirector(req)
		if origHost != "" {
			req.Host = origHost
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isReservedGatewayPrefix(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}
