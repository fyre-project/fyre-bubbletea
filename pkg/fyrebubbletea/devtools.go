package fyrebubbletea

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"charm.land/lipgloss/v2"

	"dev.fyre.bubbletea/pkg/fyrebridge"
)

// MARK: - TUI NodeHighlightOverlay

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
			tagLabel = "<" + n.Tag + ">"
			if domID, hasID := n.Attr("id"); hasID && domID != "" {
				tagLabel += "#" + domID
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

	// Place badge immediately above the highlighted box (or below if y == 0)
	// so it never overlaps the highlighted widget's interior cells.
	badgeY := y - 1
	if badgeY < 0 {
		badgeY = minInt(maxInt(0, frameH-1), y+h)
	}
	badgeX := x
	if frameW > 0 && badgeX+badgeW > frameW {
		badgeX = maxInt(0, frameW-badgeW)
	}

	// Draw ONLY the 1-cell border perimeter (┌─┐│└─┘ or ASCII +-+|+-+) as thin
	// edge strips so every single interior cell of the highlighted widget stays
	// 100% preserved and visible!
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

// MARK: - Local HTTP / JSON-RPC / MCP DevToolsServer

// DevToolsServer exposes a local HTTP + JSON-RPC 2.0 (+ MCP-compatible) DevTools
// endpoint backed by `crane-mock` `start_devtools`/`stop_devtools`.
type DevToolsServer struct {
	mu       sync.RWMutex
	engine   *Engine
	opts     fyrebridge.DevToolsOptions
	info     fyrebridge.DevToolsInfo
	server   *http.Server
	listener net.Listener
	running  bool
}

// NewDevToolsServer constructs a DevToolsServer attached to engine.
func NewDevToolsServer(engine *Engine) *DevToolsServer {
	return &DevToolsServer{engine: engine}
}

// Start launches the local HTTP/JSON-RPC server and registers its endpoints with
// the host via `crane_mock_host_start_devtools`. Passing Port: 0 binds an
// ephemeral port on localhost (127.0.0.1).
func (s *DevToolsServer) Start(opts fyrebridge.DevToolsOptions) (fyrebridge.DevToolsInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.running {
		return s.info, nil
	}
	if strings.TrimSpace(opts.Host) == "" {
		opts.Host = "127.0.0.1"
	}
	opts.Enabled = true

	addr := fmt.Sprintf("%s:%d", opts.Host, opts.Port)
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
		hostInfo = fyrebridge.DevToolsInfo{
			Active:       true,
			InspectorURL: fmt.Sprintf("ws://%s:%d/devtools/page/1", opts.Host, actualPort),
			FrontendURL:  fmt.Sprintf("http://%s:%d/", opts.Host, actualPort),
			Port:         actualPort,
		}
		if opts.EnableMCP {
			hostInfo.MCPURL = fmt.Sprintf("http://%s:%d/mcp", opts.Host, opts.MCPPort)
		}
	}

	// Ensure FrontendURL & MCPURL reflect the live bound HTTP address.
	hostInfo.Active = true
	hostInfo.Port = actualPort
	hostInfo.FrontendURL = fmt.Sprintf("http://%s:%d/", opts.Host, actualPort)
	if opts.EnableMCP {
		hostInfo.MCPURL = fmt.Sprintf("http://%s:%d/mcp", opts.Host, actualPort)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleInfo)
	mux.HandleFunc("/json", s.handleInfo)
	mux.HandleFunc("/devtools/info", s.handleInfo)
	mux.HandleFunc("/rpc", s.handleRPC)
	mux.HandleFunc("/mcp", s.handleRPC)

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 3 * time.Second,
	}

	s.opts = opts
	s.info = hostInfo
	s.listener = ln
	s.server = srv
	s.running = true

	go func() {
		_ = srv.Serve(ln)
	}()

	return hostInfo, nil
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
