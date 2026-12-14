//go:build fyre_devtools

package fyrebubbletea

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

func TestDevToolsSecurityGuardsAuthLoopbackAndEndpoints(t *testing.T) {
	host, eng := newParityEngine(t)

	host.RegisterStaticRoute("/dt", `<!doctype bubbletea+vml><vml><body>
		<Card title="Action Panel">
			<VStack spacing="1">
				<Text>Review details before continuing.</Text>
				<Button id="nested-confirm" variant="primary">Confirm</Button>
			</VStack>
		</Card>
	</body></vml>`)
	sess, err := eng.CreateTab("/dt")
	if err != nil {
		t.Fatalf("CreateTab: %v", err)
	}
	btn := sess.Store.FindByAttrID("nested-confirm")
	if btn == nil {
		t.Fatalf("nested-confirm not found")
	}
	sess.SetHighlightedNodeID(btn.ID)
	res := RenderSession(eng, sess, 80, 20, 0)
	plain := ansi.Strip(res.Content)

	// Highlight overlay badge AND original highlighted widget content MUST BOTH remain visible!
	if !strings.Contains(plain, "<Button>#nested-confirm") {
		t.Fatalf("expected highlight badge <Button>#nested-confirm:\n%s", plain)
	}
	if !strings.Contains(plain, "Confirm") {
		t.Fatalf("NodeHighlightOverlay erased nested button label 'Confirm':\n%s", plain)
	}
	if !strings.Contains(plain, "└") || !strings.Contains(plain, "┘") {
		t.Fatalf("expected perimeter border around highlighted nested button:\n%s", plain)
	}

	// Non-loopback bind host MUST be rejected!
	for _, badHost := range []string{"0.0.0.0", "::", "192.168.1.5", "example.com"} {
		if _, err := eng.StartDevTools(fyrebridge.DevToolsOptions{
			Enabled: true,
			Host:    badHost,
			Port:    0,
		}); err == nil {
			t.Fatalf("expected non-loopback DevTools host %q rejected", badHost)
		}
	}

	// Start on loopback with ephemeral port and verify 256-bit Bearer token + Origin/Host guards!
	dtInfo, err := eng.StartDevTools(fyrebridge.DevToolsOptions{
		Enabled:   true,
		Host:      "127.0.0.1",
		Port:      0,
		EnableMCP: true,
	})
	if err != nil {
		t.Fatalf("StartDevTools: %v", err)
	}
	defer eng.StopDevTools()
	if !dtInfo.Active || dtInfo.Port == 0 {
		t.Fatalf("unexpected DevToolsInfo: %+v", dtInfo)
	}
	token := eng.DevTools.Token()
	if len(token) != 64 {
		t.Fatalf("expected 64-hex-char (256-bit) random token, got len=%d", len(token))
	}

	client := &http.Client{Timeout: 3 * time.Second}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", dtInfo.Port)

	doReq := func(method, path, body, authHeader, origin, hostHdr string) (int, string) {
		t.Helper()
		var bodyReader io.Reader
		if body != "" {
			bodyReader = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, baseURL+path, bodyReader)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if authHeader != "" {
			req.Header.Set("Authorization", authHeader)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if hostHdr != "" {
			req.Host = hostHdr
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	// Missing Bearer token -> 401 Unauthorized
	if code, _ := doReq(http.MethodGet, "/json", "", "", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("missing Authorization header: status = %d, want 401", code)
	}
	// Wrong Bearer token -> 401 Unauthorized
	if code, _ := doReq(http.MethodGet, "/json", "", "Bearer deadbeef", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("wrong Bearer token: status = %d, want 401", code)
	}
	// Cross-origin Origin header -> 403 Forbidden (even with valid token!)
	if code, _ := doReq(http.MethodGet, "/json", "", "Bearer "+token, "https://evil.example", ""); code != http.StatusForbidden {
		t.Fatalf("cross-origin Origin header: status = %d, want 403", code)
	}
	// Non-loopback DNS-rebinding Host header -> 403 Forbidden!
	if code, _ := doReq(http.MethodGet, "/json", "", "Bearer "+token, "", "evil.example:9222"); code != http.StatusForbidden {
		t.Fatalf("non-loopback Host header: status = %d, want 403", code)
	}

	// Authorized GET /json -> 200 OK
	if code, body := doReq(http.MethodGet, "/json", "", "Bearer "+token, "", ""); code != http.StatusOK || !strings.Contains(body, "bubbletea") {
		t.Fatalf("GET /json status=%d body=%s", code, body)
	}

	// Authorized POST /rpc fyre.getGeometry -> 200 OK
	rpcReq := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"fyre.getGeometry","params":{"nodeId":%d}}`, btn.ID)
	if code, body := doReq(http.MethodPost, "/rpc", rpcReq, "Bearer "+token, "", ""); code != http.StatusOK || !strings.Contains(body, `"isRendered":true`) {
		t.Fatalf("POST /rpc fyre.getGeometry status=%d body=%s", code, body)
	}

	// Authorized POST /mcp tools/list includes fyre.getTree AND fyre.invokeFunction
	if code, body := doReq(http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`, "Bearer "+token, "", ""); code != http.StatusOK || !strings.Contains(body, "fyre.getTree") || !strings.Contains(body, "fyre.invokeFunction") {
		t.Fatalf("POST /mcp tools/list status=%d body=%s", code, body)
	}

	// Authorized POST /mcp tools/call fyre.getManifest
	if code, body := doReq(http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"fyre.getManifest","arguments":{}}}`, "Bearer "+token, "", ""); code != http.StatusOK || !strings.Contains(body, "bubbletea") {
		t.Fatalf("POST /mcp tools/call status=%d body=%s", code, body)
	}
}
