package fyrebubbletea

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

// slicePlainRect extracts the exact display-cell substring covered by rect from
// rendered content so tests can prove HitRects align cell-for-cell with visuals.
func slicePlainRect(content string, r HitRect) string {
	lines := strings.Split(ansi.Strip(content), "\n")
	var out []string
	for y := r.Y; y < r.Y+r.H; y++ {
		if y < 0 || y >= len(lines) {
			continue
		}
		out = append(out, ansi.Cut(lines[y], r.X, r.X+r.W))
	}
	return strings.Join(out, "\n")
}

func findHitByNodeID(res RenderResult, id fyrebridge.NodeID) (HitRect, bool) {
	for _, h := range res.HitRects {
		if h.NodeID == id {
			return h, true
		}
	}
	return HitRect{}, false
}

func TestHitRectCellAccuracyAcrossNestedContainersAndControls(t *testing.T) {
	host := fyrebridge.NewLocalVMLMockHost()
	host.RegisterStaticRoute("/grid", `<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Hit Accuracy</title>
    <style type="text/bubbletea+vss">
      .focus-btn {
        Foreground("#F3F4F6");
        &amp;:focus {
          Bold(true);
          Foreground("#00FF88");
        }
      }
    </style>
  </head>
  <body>
    <VStack spacing="1">
      <Box style="Border('double'); Padding(1, 2); Margin(1, 2)">
        <HStack spacing="2">
          <Button id="b-alpha" class="focus-btn" variant="primary">Alpha</Button>
          <Button id="b-beta" variant="secondary">Beta</Button>
          <Link id="lnk-docs" href="/docs">Docs</Link>
        </HStack>
      </Box>
      <Card title="Controls">
        <VStack spacing="1">
          <TextInput id="ti-user" label="Username" value="ada"/>
          <Checkbox id="chk-a" checked="false">Accept terms</Checkbox>
          <Toggle id="tog-b" checked="true">Live mode</Toggle>
          <RadioGroup id="rg-plan" value="pro">
            <RadioItem id="r-free" value="free">Free</RadioItem>
            <RadioItem id="r-pro" value="pro">Pro</RadioItem>
          </RadioGroup>
          <Stepper id="stp-n" label="Nodes" min="1" max="10" step="1" value="4"/>
          <Slider id="sld-p" label="Power" min="0" max="100" step="10" value="50"/>
        </VStack>
      </Card>
    </VStack>
  </body>
</vml>`)

	eng := NewEngine(host, fyrebridge.DefaultClientProfile())
	defer eng.Close()

	sess, err := eng.CreateTab("/grid")
	if err != nil {
		t.Fatalf("CreateTab failed: %v", err)
	}

	res := RenderSession(eng, sess, 90, 40, 0)

	cases := []struct {
		domID   string
		wantSub string
		kind    string
	}{
		{"b-alpha", "Alpha", "button"},
		{"b-beta", "Beta", "button"},
		{"lnk-docs", "Docs", "link"},
		{"ti-user", "ada", "textinput"},
		{"chk-a", "Accept terms", "checkbox"},
		{"tog-b", "Live mode", "toggle"},
		{"r-free", "Free", "radio"},
		{"r-pro", "Pro", "radio"},
		{"stp-n", "Nodes", "stepper"},
		{"sld-p", "Power", "slider"},
	}

	for _, tc := range cases {
		node := sess.Store.FindByAttrID(tc.domID)
		if node == nil {
			t.Fatalf("node %q not found", tc.domID)
		}
		hit, ok := findHitByNodeID(res, node.ID)
		if !ok {
			t.Fatalf("HitRect missing for %q (nodeID=%d)", tc.domID, node.ID)
		}
		if hit.Kind != tc.kind {
			t.Errorf("%q hit.Kind = %q, want %q", tc.domID, hit.Kind, tc.kind)
		}
		gotSlice := slicePlainRect(res.Content, hit)
		if !strings.Contains(gotSlice, tc.wantSub) {
			t.Errorf("%q HitRect %+v sliced %q, want substring %q", tc.domID, hit, gotSlice, tc.wantSub)
		}
		// HitTest at the center of the HitRect must return the same NodeID.
		cx, cy := hit.X+hit.W/2, hit.Y+hit.H/2
		found, hitOK := res.HitTest(cx, cy)
		if !hitOK || found.NodeID != node.ID {
			t.Errorf("%q HitTest(%d,%d) = (%+v, %v), want NodeID=%d", tc.domID, cx, cy, found, hitOK, node.ID)
		}
	}

	// Verify FocusNode syncs :focus state on the Host so VSS `&:focus` rules fire immediately.
	alphaNode := sess.Store.FindByAttrID("b-alpha")
	eng.FocusNode(sess.ID, alphaNode.ID)
	focusedAlpha := sess.Store.Node(alphaNode.ID)
	if !focusedAlpha.InteractionStates.Has(fyrebridge.InteractionFocus) {
		t.Fatalf("expected InteractionFocus set on b-alpha after FocusNode")
	}
	if !strings.Contains(strings.Join(focusedAlpha.ResolvedStyles, ";"), "#00FF88") {
		t.Fatalf("expected &:focus VSS style applied immediately after FocusNode, got %v", focusedAlpha.ResolvedStyles)
	}

	// Verify Slider left-half decrements (-10) and right-half increments (+10).
	sldNode := sess.Store.FindByAttrID("sld-p")
	sldHit, _ := findHitByNodeID(res, sldNode.ID)
	if err := eng.ClickHit(sess.ID, sldHit, 1); err != nil {
		t.Fatalf("ClickHit(slider left) error: %v", err)
	}
	if got := sess.Store.Node(sldNode.ID).ControlState.Number; got != 40 {
		t.Fatalf("Slider after left click = %g, want 40", got)
	}
	if err := eng.ClickHit(sess.ID, sldHit, sldHit.W-2); err != nil {
		t.Fatalf("ClickHit(slider right) error: %v", err)
	}
	if got := sess.Store.Node(sldNode.ID).ControlState.Number; got != 50 {
		t.Fatalf("Slider after right click = %g, want 50", got)
	}

	// Verify Stepper left-half decrements (-1) and right-half increments (+1).
	stpNode := sess.Store.FindByAttrID("stp-n")
	stpHit, _ := findHitByNodeID(res, stpNode.ID)
	if err := eng.ClickHit(sess.ID, stpHit, 1); err != nil {
		t.Fatalf("ClickHit(stepper left) error: %v", err)
	}
	if got := sess.Store.Node(stpNode.ID).ControlState.Number; got != 3 {
		t.Fatalf("Stepper after left click = %g, want 3", got)
	}
	if err := eng.ClickHit(sess.ID, stpHit, stpHit.W-1); err != nil {
		t.Fatalf("ClickHit(stepper right) error: %v", err)
	}
	if got := sess.Store.Node(stpNode.ID).ControlState.Number; got != 4 {
		t.Fatalf("Stepper after right click = %g, want 4", got)
	}
}

func TestHitRectScrollClippingAndOverlaysBlockBackground(t *testing.T) {
	host := fyrebridge.NewLocalVMLMockHost()
	host.RegisterStaticRoute("/scroll", `<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Scroll &amp; Overlays</title>
    <template name="error" presentation="replace">
      <VStack spacing="1">
        <Text>Error Occurred</Text>
        <Button id="ov-retry" action="retry" variant="primary">Retry Now</Button>
      </VStack>
    </template>
  </head>
  <body>
    <VStack spacing="0">
      <Button id="btn-top">Top Button</Button>
      <Text>Line 2</Text>
      <Text>Line 3</Text>
      <Text>Line 4</Text>
      <Text>Line 5</Text>
      <Text>Line 6</Text>
      <Button id="btn-bottom">Bottom Button</Button>
      <Modal id="test-modal" title="Confirm Overlay" open="false">
        <Button id="btn-modal-close" variant="primary">Close Now</Button>
      </Modal>
    </VStack>
  </body>
</vml>`)

	eng := NewEngine(host, fyrebridge.DefaultClientProfile())
	defer eng.Close()

	sess, err := eng.CreateTab("/scroll")
	if err != nil {
		t.Fatalf("CreateTab failed: %v", err)
	}

	topID := sess.Store.FindByAttrID("btn-top").ID
	botID := sess.Store.FindByAttrID("btn-bottom").ID

	// Viewport height=6 clips Bottom Button (at line 6, index 6).
	r0 := RenderSession(eng, sess, 60, 6, 0)
	if _, ok := findHitByNodeID(r0, topID); !ok {
		t.Fatalf("expected btn-top visible at scrollOffset=0")
	}
	if _, ok := findHitByNodeID(r0, botID); ok {
		t.Fatalf("expected btn-bottom clipped out at height=6, scrollOffset=0")
	}

	// Scroll down by 2 lines -> btn-top clipped off top, btn-bottom now visible and cell-accurate!
	sess.ScrollBy(2)
	rScrolled := RenderSession(eng, sess, 60, 6, 0)
	if _, ok := findHitByNodeID(rScrolled, topID); ok {
		t.Fatalf("expected btn-top clipped off top at scrollOffset=2")
	}
	botHit, ok := findHitByNodeID(rScrolled, botID)
	if !ok {
		t.Fatalf("expected btn-bottom visible after scrolling down")
	}
	if got := slicePlainRect(rScrolled.Content, botHit); !strings.Contains(got, "Bottom Button") {
		t.Fatalf("scrolled btn-bottom hit %+v sliced %q, want Bottom Button", botHit, got)
	}

	// Open Modal -> ONLY modal's Close Now button should exist in HitRects (background blocked!).
	sess.SetScrollOffset(0)
	modalNode := sess.Store.FindByAttrID("test-modal")
	_, _ = host.EmitOps(sess.ID, []fyrebridge.RenderOp{
		fyrebridge.SetAttributeOp{NodeID: modalNode.ID, Name: "open", Value: "true"},
	})
	rModal := RenderSession(eng, sess, 70, 20, 0)
	if !rModal.HasModal {
		t.Fatalf("expected HasModal=true")
	}
	if _, ok := findHitByNodeID(rModal, topID); ok {
		t.Fatalf("background btn-top must NOT be clickable while modal is open")
	}
	closeID := sess.Store.FindByAttrID("btn-modal-close").ID
	closeHit, ok := findHitByNodeID(rModal, closeID)
	if !ok {
		t.Fatalf("expected btn-modal-close HitRect in modal overlay")
	}
	if got := slicePlainRect(rModal.Content, closeHit); !strings.Contains(got, "Close Now") {
		t.Fatalf("modal close hit %+v sliced %q, want Close Now", closeHit, got)
	}

	// Open Confirm Dialog -> ONLY dialog-ok and dialog-cancel exist in HitRects!
	reqID := host.RequestDialog(sess.ID, fyrebridge.DialogRequest{
		Kind:    fyrebridge.DialogConfirm,
		Title:   "Delete Item",
		Message: "Are you sure?",
	})
	rDlg := RenderSession(eng, sess, 70, 20, 0)
	if !rDlg.HasDialog {
		t.Fatalf("expected HasDialog=true")
	}
	var okHit, cancelHit HitRect
	var hasOK, hasCancel bool
	for _, h := range rDlg.HitRects {
		switch h.Kind {
		case "dialog-ok":
			okHit, hasOK = h, true
		case "dialog-cancel":
			cancelHit, hasCancel = h, true
		default:
			t.Errorf("unexpected non-dialog hit while dialog active: %+v", h)
		}
	}
	if !hasOK || !hasCancel {
		t.Fatalf("expected both dialog-ok and dialog-cancel HitRects, got %+v", rDlg.HitRects)
	}
	if got := slicePlainRect(rDlg.Content, okHit); !strings.Contains(got, "OK") {
		t.Fatalf("dialog-ok hit %+v sliced %q, want OK", okHit, got)
	}
	if got := slicePlainRect(rDlg.Content, cancelHit); !strings.Contains(got, "Cancel") {
		t.Fatalf("dialog-cancel hit %+v sliced %q, want Cancel", cancelHit, got)
	}
	if err := eng.ClickHit(sess.ID, cancelHit, 1); err != nil {
		t.Fatalf("ClickHit(dialog-cancel) failed: %v", err)
	}
	if resp, ok := host.DialogResponseFor(reqID); !ok || resp.Accepted {
		t.Fatalf("expected cancelled dialog response, got %+v (ok=%v)", resp, ok)
	}

	// Trigger HTTP 503 lifecycle replace overlay -> ONLY Retry Now button is hit-testable, and clicking it recovers!
	host.RegisterFailingRoute("/down", 503, "Maintenance")
	_ = eng.Navigate(sess.ID, "/down")
	rErr := RenderSession(eng, sess, 70, 20, 0)
	if rErr.ActiveLifecycleTier != fyrebridge.LifecycleTierLive {
		t.Fatalf("expected Tier 1 lifecycle error overlay")
	}
	if len(rErr.HitRects) != 1 || rErr.HitRects[0].Action != "retry" {
		t.Fatalf("expected single retry HitRect on lifecycle overlay, got %+v", rErr.HitRects)
	}
	if got := slicePlainRect(rErr.Content, rErr.HitRects[0]); !strings.Contains(got, "Retry Now") {
		t.Fatalf("lifecycle retry hit %+v sliced %q, want Retry Now", rErr.HitRects[0], got)
	}
	host.RegisterStaticRoute("/down", `<!doctype bubbletea+vml><vml><body><Text>Back Online</Text></body></vml>`)
	if err := eng.ClickHit(sess.ID, rErr.HitRects[0], 1); err != nil {
		t.Fatalf("ClickHit(lifecycle retry) failed: %v", err)
	}
	rRec := RenderSession(eng, sess, 70, 20, 0)
	if !strings.Contains(ansi.Strip(rRec.Content), "Back Online") {
		t.Fatalf("expected Back Online after clicking Retry Now, got:\n%s", ansi.Strip(rRec.Content))
	}
}

func TestHitRectTableRowsAndTabsAndWrappedHStack(t *testing.T) {
	host := fyrebridge.NewLocalVMLMockHost()
	host.RegisterStaticRoute("/data", `<!doctype bubbletea+vml>
<vml>
  <body>
    <VStack spacing="1">
      <HStack spacing="1">
        <Button id="w1">First Long Button</Button>
        <Button id="w2">Second Long Button</Button>
        <Button id="w3">Third Wrapped Button</Button>
      </HStack>
      <Table id="tbl" headers="Name,Role">
        <Row><Cell>Ada</Cell><Cell>Architect</Cell></Row>
        <Row><Cell>Grace</Cell><Cell>Compiler</Cell></Row>
      </Table>
      <Tabs id="tabs" selected="one">
        <Tab id="t1" value="one" label="First Tab"><Text>Panel One</Text></Tab>
        <Tab id="t2" value="two" label="Second Tab"><Text>Panel Two</Text></Tab>
      </Tabs>
    </VStack>
  </body>
</vml>`)

	eng := NewEngine(host, fyrebridge.DefaultClientProfile())
	defer eng.Close()

	sess, err := eng.CreateTab("/data")
	if err != nil {
		t.Fatalf("CreateTab failed: %v", err)
	}

	// Render narrow enough (44 cols) that w3 wraps onto a second HStack row!
	res := RenderSession(eng, sess, 44, 30, 0)

	w1Hit, _ := findHitByNodeID(res, sess.Store.FindByAttrID("w1").ID)
	w3Hit, _ := findHitByNodeID(res, sess.Store.FindByAttrID("w3").ID)
	if w3Hit.Y <= w1Hit.Y {
		t.Fatalf("expected w3 to wrap below w1: w1=%+v w3=%+v", w1Hit, w3Hit)
	}
	if got := slicePlainRect(res.Content, w3Hit); !strings.Contains(got, "Third Wrapped Button") {
		t.Fatalf("wrapped w3 hit %+v sliced %q, want Third Wrapped Button", w3Hit, got)
	}

	// Verify Table row 1 ("Grace") hit rect slices "Grace" and ClickHit selects row 1.
	tblID := sess.Store.FindByAttrID("tbl").ID
	var row1Hit HitRect
	foundRow1 := false
	for _, h := range res.HitRects {
		if h.NodeID == tblID && h.Kind == "table" && h.RowIndex == 1 {
			row1Hit = h
			foundRow1 = true
			break
		}
	}
	if !foundRow1 {
		t.Fatalf("expected Table row 1 HitRect, got %+v", res.HitRects)
	}
	if got := slicePlainRect(res.Content, row1Hit); !strings.Contains(got, "Grace") {
		t.Fatalf("table row 1 hit %+v sliced %q, want Grace", row1Hit, got)
	}
	if err := eng.ClickHit(sess.ID, row1Hit, 2); err != nil {
		t.Fatalf("ClickHit(table row 1) failed: %v", err)
	}
	if sess.FocusedNodeID() != tblID || sess.SelectedRow(tblID) != 1 {
		t.Fatalf("after clicking table row 1: focused=%d (want %d), selectedRow=%d (want 1)",
			sess.FocusedNodeID(), tblID, sess.SelectedRow(tblID))
	}

	// Verify Tab 2 ("Second Tab") hit rect switches tab!
	t2ID := sess.Store.FindByAttrID("t2").ID
	t2Hit, ok := findHitByNodeID(res, t2ID)
	if !ok {
		t.Fatalf("expected Tab 2 HitRect")
	}
	if got := slicePlainRect(res.Content, t2Hit); !strings.Contains(got, "Second Tab") {
		t.Fatalf("tab 2 hit %+v sliced %q, want Second Tab", t2Hit, got)
	}
	if err := eng.ClickHit(sess.ID, t2Hit, 1); err != nil {
		t.Fatalf("ClickHit(tab 2) failed: %v", err)
	}
	resAfterTab := RenderSession(eng, sess, 44, 30, 0)
	if !strings.Contains(ansi.Strip(resAfterTab.Content), "Panel Two") {
		t.Fatalf("expected Panel Two after clicking Second Tab:\n%s", ansi.Strip(resAfterTab.Content))
	}
}
