package fyrebubbletea

import (
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

// DeepLinkMatch holds matched route parameters and query values for a deep link.
type DeepLinkMatch struct {
	RawURL string
	Scheme string
	Host   string
	Path   string
	Params map[string]string
	Query  url.Values
}

// DeepLinkHandler handles a matched deep-link URL and returns either an
// internal target route path to navigate to (or "" if fully handled) and an error.
type DeepLinkHandler func(match DeepLinkMatch) (targetRoute string, err error)

type deepLinkRoute struct {
	segments []string
	handler  DeepLinkHandler
}

// DeepLinkRouter parses, validates, and dispatches custom-scheme (`fyre://`)
// and universal (`https://`) deep-link URLs into an Engine tab.
type DeepLinkRouter struct {
	mu             sync.RWMutex
	allowedSchemes map[string]bool
	routes         []deepLinkRoute
	fallback       DeepLinkHandler
}

// NewDeepLinkRouter constructs a DeepLinkRouter allowing `fyre`, `https`, and `http` schemes.
func NewDeepLinkRouter(allowedSchemes ...string) *DeepLinkRouter {
	schemes := map[string]bool{
		"fyre":  true,
		"https": true,
		"http":  true,
	}
	if len(allowedSchemes) > 0 {
		schemes = make(map[string]bool, len(allowedSchemes))
		for _, s := range allowedSchemes {
			if t := strings.ToLower(strings.TrimSpace(s)); t != "" {
				schemes[t] = true
			}
		}
	}
	return &DeepLinkRouter{
		allowedSchemes: schemes,
	}
}

// Handle registers a deep-link path pattern (supporting `:param` segments like
// `/items/:id` or wildcard `*`) mapped to handler.
func (r *DeepLinkRouter) Handle(pattern string, handler DeepLinkHandler) {
	if handler == nil {
		return
	}
	segs := splitRouteSegments(pattern)
	r.mu.Lock()
	r.routes = append(r.routes, deepLinkRoute{segments: segs, handler: handler})
	r.mu.Unlock()
}

// SetFallback registers a default handler invoked when no pattern matches.
func (r *DeepLinkRouter) SetFallback(handler DeepLinkHandler) {
	r.mu.Lock()
	r.fallback = handler
	r.mu.Unlock()
}

// Resolve validates rawURL against allowedSchemes and client-spec v1.2.0 deep-link
// security rules (no control chars, no percent-encoded CRLF/NUL, no path traversal,
// no userinfo, no relative paths, no dangerous schemes) and resolves it via registered
// patterns into a target route path. Unsafe or disallowed URLs return an error
// tagged with `FYRE-NAV-003`.
func (r *DeepLinkRouter) Resolve(rawURL string) (DeepLinkMatch, string, error) {
	sanitized, ok := SanitizeURL(rawURL, "", URLContextDeepLink)
	if !ok {
		return DeepLinkMatch{}, "", fmt.Errorf("%s: disallowed or malformed deep-link URL %q", fyrebridge.DiagNavInvalid, rawURL)
	}
	u, err := url.Parse(sanitized)
	if err != nil {
		return DeepLinkMatch{}, "", fmt.Errorf("%s: malformed deep-link URL %q: %w", fyrebridge.DiagNavInvalid, sanitized, err)
	}

	scheme := strings.ToLower(u.Scheme)
	r.mu.RLock()
	allowed := scheme != "" && r.allowedSchemes[scheme]
	routes := append([]deepLinkRoute(nil), r.routes...)
	fallback := r.fallback
	r.mu.RUnlock()

	if !allowed {
		return DeepLinkMatch{}, "", fmt.Errorf("%s: disallowed deep-link scheme %q in %q", fyrebridge.DiagNavInvalid, scheme, sanitized)
	}

	trimmed := sanitized

	path := u.Path
	// For custom schemes like `fyre://navigation/detail/1`, treat host as first path segment.
	if scheme != "" && scheme != "http" && scheme != "https" && u.Host != "" {
		if path == "" || path == "/" {
			path = "/" + u.Host
		} else {
			path = "/" + u.Host + path
		}
	}
	if path == "" {
		path = "/"
	}

	match := DeepLinkMatch{
		RawURL: trimmed,
		Scheme: scheme,
		Host:   u.Host,
		Path:   path,
		Params: make(map[string]string),
		Query:  u.Query(),
	}

	inputSegs := splitRouteSegments(path)
	for _, rt := range routes {
		if params, ok := matchSegments(rt.segments, inputSegs); ok {
			match.Params = params
			target, herr := rt.handler(match)
			return match, target, herr
		}
	}
	if fallback != nil {
		target, herr := fallback(match)
		return match, target, herr
	}
	return match, path, nil
}

// Dispatch resolves rawURL and navigates tabID on engine. Records `FYRE-NAV-003`
// on engine's diagnostic sink if validation fails.
func (r *DeepLinkRouter) Dispatch(engine *Engine, tabID fyrebridge.TabID, rawURL string) error {
	_, target, err := r.Resolve(rawURL)
	if err != nil {
		if engine != nil {
			engine.RecordDiagnostic(tabID, fyrebridge.Diagnostic{
				Severity: fyrebridge.DiagnosticError,
				Code:     fyrebridge.DiagNavInvalid,
				Message:  err.Error(),
			})
		}
		return err
	}
	if target == "" || engine == nil {
		return nil
	}
	return engine.Navigate(tabID, target)
}

func splitRouteSegments(path string) []string {
	clean := strings.Trim(strings.TrimSpace(path), "/")
	if clean == "" {
		return nil
	}
	return strings.Split(clean, "/")
}

func matchSegments(pattern, input []string) (map[string]string, bool) {
	params := make(map[string]string)
	for i, p := range pattern {
		if p == "*" {
			params["*"] = strings.Join(input[i:], "/")
			return params, true
		}
		if i >= len(input) {
			return nil, false
		}
		if strings.HasPrefix(p, ":") && len(p) > 1 {
			params[p[1:]] = input[i]
			continue
		}
		if p != input[i] {
			return nil, false
		}
	}
	if len(pattern) != len(input) {
		return nil, false
	}
	return params, true
}
