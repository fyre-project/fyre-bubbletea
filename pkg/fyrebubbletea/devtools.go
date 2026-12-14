//go:build fyre_devtools

package fyrebubbletea

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

// ErrDevToolsDisabled is returned in default Release builds (without `-tags fyre_devtools`).
var ErrDevToolsDisabled = errors.New("fyre_devtools: DevTools server is disabled in release builds")

// MARK: - TUI NodeHighlightOverlay (build-tag gated behind `fyre_devtools`)

// RenderHighlightOverlay draws a live inspector highlight frame & coordinate/tag
// badge for nodeID directly over renderedFrame using its GeometrySnapshot Rect.
func RenderHighlightOverlay(
	renderedFrame string,
	geom *fyrebridge.GeometrySnapshot,
	store *Store,
	nodeID fyrebridge.NodeID,
	width, height int,
	pal themePalette,
) string {
	if nodeID == 0 || geom == nil || strings.TrimSpace(renderedFrame) == "" {
		return renderedFrame
	}
	box, ok := geom.LayoutBox(nodeID)
	if !ok || box.Width <= 0 || box.Height <= 0 {
		return renderedFrame
	}

	x := int(math.Round(box.X))
	y := int(math.Round(box.Y))
	w := int(math.Round(box.Width))
	h := int(math.Round(box.Height))
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if w < 2 {
		w = 2
	}
	if h < 1 {
		h = 1
	}

	tagLabel := fmt.Sprintf("node#%d", nodeID)
	if store != nil {
		if n := store.Node(nodeID); n != nil {
			tagLabel = "<" + SanitizeTerminalText(n.Tag, true) + ">"
			if domID, hasID := n.Attr("id"); hasID && domID != "" {
				tagLabel += "#" + SanitizeTerminalText(domID, true)
			}
		}
	}
	badgeText := fmt.Sprintf(" %s %dx%d @(%d,%d) ", tagLabel, w, h, x, y)
	badgeStyle := lipgloss.NewStyle().Bold(true)
	if pal.mono {
		badgeStyle = badgeStyle.Reverse(true)
	} else {
		badgeStyle = badgeStyle.Foreground(lipgloss.Color("#0B1120")).Background(lipgloss.Color("#F59E0B"))
	}
	badge := badgeStyle.Render(badgeText)
	badgeW := lipgloss.Width(badge)

	frameW := width
	if frameW <= 0 {
		frameW = lipgloss.Width(renderedFrame)
	}
	frameH := height
	if frameH <= 0 {
		frameH = lipgloss.Height(renderedFrame)
	}
	if frameW > 0 && x >= frameW {
		x = maxInt(0, frameW-1)
	}
	if frameH > 0 && y >= frameH {
		y = maxInt(0, frameH-1)
	}
	if frameW > 0 && x+w > frameW {
		w = maxInt(1, frameW-x)
	}
	if frameH > 0 && y+h > frameH {
		h = maxInt(1, frameH-y)
	}

	badgeY := y - 1
	if badgeY < 0 {
		badgeY = minInt(maxInt(0, frameH-1), y+h)
	}
	badgeX := x
	if frameW > 0 && badgeX+badgeW > frameW {
		badgeX = maxInt(0, frameW-badgeW)
	}

	border := pal.normalBorder()
	edgeStyle := lipgloss.NewStyle().Bold(true)
	if !pal.mono {
		edgeStyle = edgeStyle.Foreground(lipgloss.Color("#F59E0B"))
	}

	layers := make([]*lipgloss.Layer, 0, 6)
	layers = append(layers, lipgloss.NewLayer(renderedFrame).X(0).Y(0).Z(0))

	hasLeft := x > 0
	hasRight := frameW <= 0 || x+w < frameW
	horizX := x
	if hasLeft {
		horizX = x - 1
	}

	if y > 0 {
		var top strings.Builder
		if hasLeft {
			top.WriteString(border.TopLeft)
		}
		top.WriteString(strings.Repeat(border.Top, w))
		if hasRight {
			top.WriteString(border.TopRight)
		}
		layers = append(layers, lipgloss.NewLayer(edgeStyle.Render(top.String())).X(horizX).Y(y-1).Z(15))
	}

	if frameH <= 0 || y+h < frameH {
		var bot strings.Builder
		if hasLeft {
			bot.WriteString(border.BottomLeft)
		}
		bot.WriteString(strings.Repeat(border.Bottom, w))
		if hasRight {
			bot.WriteString(border.BottomRight)
		}
		layers = append(layers, lipgloss.NewLayer(edgeStyle.Render(bot.String())).X(horizX).Y(y+h).Z(15))
	}

	if hasLeft && h > 0 {
		leftCell := edgeStyle.Render(border.Left)
		leftLines := make([]string, h)
		for i := range leftLines {
			leftLines[i] = leftCell
		}
		layers = append(layers, lipgloss.NewLayer(strings.Join(leftLines, "\n")).X(x-1).Y(y).Z(15))
	}

	if hasRight && h > 0 {
		rightCell := edgeStyle.Render(border.Right)
		rightLines := make([]string, h)
		for i := range rightLines {
			rightLines[i] = rightCell
		}
		layers = append(layers, lipgloss.NewLayer(strings.Join(rightLines, "\n")).X(x+w).Y(y).Z(15))
	}

	layers = append(layers, lipgloss.NewLayer(badge).X(badgeX).Y(badgeY).Z(25))

	comp := lipgloss.NewCompositor(layers...)
	return comp.Render()
}

// MARK: - Loopback-Only, Bearer-Authenticated HTTP / JSON-RPC / MCP DevToolsServer

// DevToolsServer exposes a loopback-only, 256-bit Bearer-authenticated HTTP +
// JSON-RPC 2.0 (+ MCP-compatible) DevTools endpoint compiled ONLY when built
// with `-tags fyre_devtools`.
type DevToolsServer struct {
	mu        sync.RWMutex
	engine    *Engine
	opts      fyrebridge.DevToolsOptions
	info      fyrebridge.DevToolsInfo
	authToken string
	boundHost string
	server    *http.Server
	listener  net.Listener
	running   bool
}

// NewDevToolsServer constructs a DevToolsServer attached to engine.
func NewDevToolsServer(engine *Engine) *DevToolsServer {
	return &DevToolsServer{engine: engine}
}

func normalizeLoopbackHost(raw string) (string, bool) {
	h := strings.TrimSpace(raw)
	if h == "" || strings.EqualFold(h, "localhost") || h == "127.0.0.1" {
		return "127.0.0.1", true
	}
	if h == "::1" || h == "[::1]" {
		return "::1", true
	}
	return "", false
}

func generateBearerToken() (string, error) {
	var raw [32]byte // 256 bits of cryptographic entropy
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// Start launches the loopback-only HTTP/JSON-RPC server with a fresh 256-bit
// random Bearer token and strict Origin + Host validation. Non-loopback bind
// addresses (e.g. 0.0.0.0, ::, LAN IPs) are rejected with FYRE-DEVTOOLS-001.
func (s *DevToolsServer) Start(opts fyrebridge.DevToolsOptions) (fyrebridge.DevToolsInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.running {
		return s.info, nil
	}

	loopbackHost, ok := normalizeLoopbackHost(opts.Host)
	if !ok {
		return fyrebridge.DevToolsInfo{}, fmt.Errorf(
			"%s: refusing non-loopback DevTools bind host %q (only 127.0.0.1 or ::1 permitted)",
			fyrebridge.DiagDevTools,
			opts.Host,
		)
	}
	opts.Host = loopbackHost
	opts.Enabled = true

	token, err := generateBearerToken()
	if err != nil {
		return fyrebridge.DevToolsInfo{}, fmt.Errorf("%s: failed to generate auth token: %w", fyrebridge.DiagDevTools, err)
	}

	addr := net.JoinHostPort(loopbackHost, fmt.Sprintf("%d", opts.Port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fyrebridge.DevToolsInfo{}, fmt.Errorf("%s: failed to bind devtools server on %s: %w", fyrebridge.DiagDevTools, addr, err)
	}
	actualPort := uint16(ln.Addr().(*net.TCPAddr).Port)
	opts.Port = actualPort
	if opts.EnableMCP && opts.MCPPort == 0 {
		opts.MCPPort = actualPort
	}

	var hostInfo fyrebridge.DevToolsInfo
	if s.engine != nil && s.engine.Host != nil {
		info, herr := s.engine.Host.StartDevTools(opts)
		if herr != nil {
			_ = ln.Close()
			return fyrebridge.DevToolsInfo{}, herr
		}
		hostInfo = info
	} else {
		hostPort := net.JoinHostPort(loopbackHost, fmt.Sprintf("%d", actualPort))
		hostInfo = fyrebridge.DevToolsInfo{
			Active:       true,
			InspectorURL: fmt.Sprintf("ws://%s/devtools/page/1", hostPort),
			FrontendURL:  fmt.Sprintf("http://%s/", hostPort),
			Port:         actualPort,
		}
		if opts.EnableMCP {
			hostInfo.MCPURL = fmt.Sprintf("http://%s/mcp", hostPort)
		}
	}

	hostPort := net.JoinHostPort(loopbackHost, fmt.Sprintf("%d", actualPort))
	hostInfo.Active = true
	hostInfo.Port = actualPort
	hostInfo.FrontendURL = fmt.Sprintf("http://%s/", hostPort)
	if opts.EnableMCP {
		hostInfo.MCPURL = fmt.Sprintf("http://%s/mcp", hostPort)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.withSecurityGuards(s.handleInfo))
	mux.HandleFunc("/json", s.withSecurityGuards(s.handleInfo))
	mux.HandleFunc("/devtools/info", s.withSecurityGuards(s.handleInfo))
	mux.HandleFunc("/rpc", s.withSecurityGuards(s.handleRPC))
	mux.HandleFunc("/mcp", s.withSecurityGuards(s.handleRPC))

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 3 * time.Second,
	}

	s.opts = opts
	s.info = hostInfo
	s.authToken = token
	s.boundHost = loopbackHost
	s.listener = ln
	s.server = srv
	s.running = true

	go func() {
		_ = srv.Serve(ln)
	}()

	return hostInfo, nil
}

// Token returns the active 256-bit Bearer authentication token required in
// `Authorization: Bearer <token>` headers for all DevTools HTTP/RPC requests.
func (s *DevToolsServer) Token() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.authToken
}

func (s *DevToolsServer) withSecurityGuards(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 1. Reject cross-origin requests (and any browser Origin header) with 403 Forbidden.
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			if !s.isSameLoopbackOrigin(origin) {
				http.Error(w, "forbidden: cross-origin devtools request rejected", http.StatusForbidden)
				return
			}
		}

		// 2. DNS rebinding protection: validate Host header resolves to loopback.
		if !isLoopbackHostHeader(r.Host) {
			http.Error(w, "forbidden: non-loopback Host header rejected", http.StatusForbidden)
			return
		}

		// 3. Require 256-bit random Bearer token verified in constant time.
		s.mu.RLock()
		expected := s.authToken
		s.mu.RUnlock()

		authHdr := r.Header.Get("Authorization")
		const prefix = "Bearer "
		if expected == "" || !strings.HasPrefix(authHdr, prefix) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="fyre-devtools"`)
			http.Error(w, "unauthorized: Bearer token required", http.StatusUnauthorized)
			return
		}
		provided := authHdr[len(prefix):]
		if subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="fyre-devtools"`)
			http.Error(w, "unauthorized: invalid Bearer token", http.StatusUnauthorized)
			return
		}

		next(w, r)
	}
}

func (s *DevToolsServer) isSameLoopbackOrigin(origin string) bool {
	s.mu.RLock()
	port := s.info.Port
	boundHost := s.boundHost
	s.mu.RUnlock()
	if port == 0 {
		return false
	}
	expected := fmt.Sprintf("http://%s", net.JoinHostPort(boundHost, fmt.Sprintf("%d", port)))
	return origin == expected
}

func isLoopbackHostHeader(hostHdr string) bool {
	h := strings.TrimSpace(hostHdr)
	if h == "" {
		return false
	}
	host, _, err := net.SplitHostPort(h)
	if err != nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return host == "127.0.0.1" || host == "::1" || strings.EqualFold(host, "localhost")
}

// Stop gracefully shuts down the HTTP server and calls `crane_mock_host_stop_devtools`.
func (s *DevToolsServer) Stop() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	srv := s.server
	ln := s.listener
	s.server = nil
	s.listener = nil
	s.running = false
	s.authToken = ""
	s.info.Active = false
	eng := s.engine
	s.mu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
	if eng != nil && eng.Host != nil {
		eng.Host.StopDevTools()
	}
}

func (s *DevToolsServer) detach() {
	s.mu.Lock()
	s.engine = nil
	s.mu.Unlock()
}

// Info returns the active DevToolsInfo snapshot.
func (s *DevToolsServer) Info() fyrebridge.DevToolsInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.info
}

// Running reports whether the DevToolsServer is currently listening.
func (s *DevToolsServer) Running() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.running
}

func (s *DevToolsServer) handleInfo(w http.ResponseWriter, _ *http.Request) {
	info := s.Info()
	var manifest fyrebridge.DialectManifest
	if s.engine != nil {
		manifest = s.engine.BuildDialectManifest()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"devtools": info,
		"dialect":  fyrebridge.Dialect,
		"manifest": manifest,
	})
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

func (s *DevToolsServer) handleRPC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req rpcRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeRPC(w, rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error: " + err.Error()}})
		return
	}
	res, rpcErr := s.dispatchRPC(req.Method, req.Params)
	writeRPC(w, rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  res,
		Error:   rpcErr,
	})
}

func writeRPC(w http.ResponseWriter, resp rpcResponse) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *DevToolsServer) dispatchRPC(method string, rawParams json.RawMessage) (any, *rpcError) {
	eng := s.engine
	if eng == nil {
		return nil, &rpcError{Code: -32000, Message: "engine unavailable"}
	}

	switch method {
	case "fyre.getManifest":
		manifest := eng.BuildDialectManifest()
		wireBytes := fyrebridge.EncodeDialectManifest(manifest)
		if js, ok := fyrebridge.WireToJSON(fyrebridge.WireKindDialectManifest, wireBytes); ok {
			var parsed any
			if json.Unmarshal([]byte(js), &parsed) == nil {
				return parsed, nil
			}
		}
		return manifest, nil

	case "fyre.getTree":
		sess := eng.ActiveSession()
		if sess == nil {
			return map[string]any{"root": nil}, nil
		}
		root := sess.Store.Root()
		vml := ""
		if root != nil {
			vml = fyrebridge.SerializeVML(root)
		}
		return map[string]any{
			"tabId":     sess.ID,
			"url":       sess.CurrentURL(),
			"nodeCount": sess.Store.NodeCount(),
			"revision":  sess.Store.Revision(),
			"vml":       vml,
		}, nil

	case "fyre.getGeometry":
		var params struct {
			NodeID uint64 `json:"nodeId"`
		}
		_ = json.Unmarshal(rawParams, &params)
		sess := eng.ActiveSession()
		if sess == nil || sess.Geometry == nil {
			return map[string]any{"trackedCount": 0}, nil
		}
		out := map[string]any{
			"viewport":     sess.Geometry.Viewport(),
			"trackedCount": sess.Geometry.TrackedCount(),
		}
		if params.NodeID > 0 {
			nid := fyrebridge.NodeID(params.NodeID)
			if box, ok := sess.Geometry.LayoutBox(nid); ok {
				out["box"] = box
			}
			out["isRendered"] = sess.Geometry.IsRendered(nid)
			if txt, ok := sess.Geometry.RenderedText(nid); ok {
				out["renderedText"] = txt
			}
		}
		return out, nil

	case "fyre.getDiagnostics":
		sess := eng.ActiveSession()
		var diags []fyrebridge.Diagnostic
		if sess != nil {
			diags = sess.Store.Diagnostics()
		}
		return map[string]any{
			"diagnostics": diags,
			"sinkRecords": eng.Diagnostics().Records(),
		}, nil

	case "fyre.highlightNode":
		var params struct {
			NodeID uint64 `json:"nodeId"`
		}
		_ = json.Unmarshal(rawParams, &params)
		if sess := eng.ActiveSession(); sess != nil {
			sess.SetHighlightedNodeID(fyrebridge.NodeID(params.NodeID))
		}
		return map[string]any{"ok": true, "highlightedNodeId": params.NodeID}, nil

	case "fyre.invokeCapability":
		var params struct {
			CapabilityID string          `json:"capabilityId"`
			Method       string          `json:"method"`
			Payload      json.RawMessage `json:"payload"`
		}
		if err := json.Unmarshal(rawParams, &params); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		res, err := eng.InvokeCapability(params.CapabilityID, params.Method, string(params.Payload))
		if err != nil {
			return nil, &rpcError{Code: -32001, Message: err.Error()}
		}
		var parsed any
		if json.Unmarshal([]byte(res), &parsed) == nil {
			return parsed, nil
		}
		return res, nil

	case "fyre.invokeFunction":
		var params struct {
			TabID    uint64          `json:"tabId"`
			NodeID   uint64          `json:"nodeId"`
			Function string          `json:"function"`
			Arg      json.RawMessage `json:"arg"`
		}
		if err := json.Unmarshal(rawParams, &params); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		tid := fyrebridge.TabID(params.TabID)
		if tid == 0 {
			if sess := eng.ActiveSession(); sess != nil {
				tid = sess.ID
			}
		}
		res, err := eng.InvokeFunction(tid, fyrebridge.NodeID(params.NodeID), params.Function, string(params.Arg))
		if err != nil {
			return nil, &rpcError{Code: -32002, Message: err.Error()}
		}
		return res, nil

	case "tools/list":
		return map[string]any{
			"tools": []map[string]any{
				{"name": "fyre.getManifest", "description": "Inspect Bubble Tea DialectManifest"},
				{"name": "fyre.getTree", "description": "Inspect active tab VML tree"},
				{"name": "fyre.getGeometry", "description": "Inspect live GeometrySnapshot cell layout"},
				{"name": "fyre.getDiagnostics", "description": "Inspect structured FYRE-* diagnostics"},
				{"name": "fyre.highlightNode", "description": "Toggle TUI NodeHighlightOverlay on a NodeID"},
				{"name": "fyre.invokeCapability", "description": "Invoke a registered TUI capability"},
				{"name": "fyre.invokeFunction", "description": "Invoke a registered native element function"},
			},
		}, nil

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(rawParams, &params); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		return s.dispatchRPC(params.Name, params.Arguments)

	default:
		return nil, &rpcError{Code: -32601, Message: fmt.Sprintf("method %q not found", method)}
	}
}
