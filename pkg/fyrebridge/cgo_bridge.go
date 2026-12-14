package fyrebridge

/*
#cgo CFLAGS: -I${SRCDIR}/../../include
#cgo darwin,arm64 LDFLAGS: ${SRCDIR}/../../native/macos-arm64/libcrane_mock.a
#cgo darwin,amd64 LDFLAGS: ${SRCDIR}/../../native/macos-x86_64/libcrane_mock.a
#cgo linux,amd64 LDFLAGS: ${SRCDIR}/../../native/linux-x86_64/libcrane_mock.a -lm -lpthread
#cgo linux,arm64 LDFLAGS: ${SRCDIR}/../../native/linux-aarch64/libcrane_mock.a -lm -lpthread
#cgo windows,amd64 LDFLAGS: ${SRCDIR}/../../native/windows-x86_64/libcrane_mock.a
#cgo windows,arm64 LDFLAGS: ${SRCDIR}/../../native/windows-aarch64/libcrane_mock.a

#include "crane_mock.h"
#include <stdint.h>

crane_owned_bytes_t fyre_alloc_and_copy(const uint8_t *src, size_t len);

crane_mock_status fyre_vml_parse_ex(
    const uint8_t *vml_ptr, size_t vml_len,
    crane_node_id *io_next_node_id,
    bool extract_envelope,
    crane_owned_bytes_t *out_wire,
    crane_owned_bytes_t *out_err,
    uint32_t *out_err_line,
    uint32_t *out_err_col
);

crane_mock_status fyre_vml_serialize(
    const uint8_t *wire_ptr, size_t wire_len,
    crane_owned_bytes_t *out_vml
);

crane_mock_status fyre_vss_strip_comments(
    const uint8_t *css_ptr, size_t css_len,
    crane_owned_bytes_t *out_clean
);

crane_mock_status fyre_vss_resolve_url_ex(
    const uint8_t *raw_ptr, size_t raw_len,
    const uint8_t *base_ptr, size_t base_len,
    bool allow_data_scheme,
    crane_owned_bytes_t *out_resolved
);

crane_mock_status fyre_vss_parse(
    const uint8_t *css_ptr, size_t css_len,
    const uint8_t *base_ptr, size_t base_len,
    crane_owned_bytes_t *out_wire
);

crane_mock_status fyre_vss_parse_inline_style(
    const uint8_t *style_ptr, size_t style_len,
    crane_owned_bytes_t *out_wire
);

crane_mock_status fyre_vss_resolve(
    const uint8_t *req_ptr, size_t req_len,
    bool has_probe,
    uintptr_t probe_handle,
    crane_owned_bytes_t *out_wire
);

crane_mock_status fyre_accept_parse_detailed(
    const uint8_t *hdr_ptr, size_t hdr_len,
    const uint8_t *filter_ptr, size_t filter_len,
    crane_owned_bytes_t *out_profile_wire,
    double *out_quality
);

crane_mock_status fyre_accept_format(
    const uint8_t *prof_ptr, size_t prof_len,
    crane_owned_bytes_t *out_header
);

crane_mock_host_t *fyre_host_create(
    uint32_t mode,
    const uint8_t *dialect_ptr, size_t dialect_len,
    uintptr_t event_handle
);

void fyre_host_clear_delegate(crane_mock_host_t *host);
void fyre_host_set_input_hook(crane_mock_host_t *host, uintptr_t hook_handle);
void fyre_host_set_dialog_hook(crane_mock_host_t *host, uintptr_t hook_handle);

crane_mock_status fyre_host_register_route(
    crane_mock_host_t *host,
    const uint8_t *path_ptr, size_t path_len,
    const uint8_t *vml_ptr, size_t vml_len,
    bool offline_cached
);

crane_mock_status fyre_host_register_dynamic_route(
    crane_mock_host_t *host,
    const uint8_t *path_ptr, size_t path_len,
    uintptr_t handler_handle,
    bool offline_cached
);

crane_mock_status fyre_host_register_failing_route(
    crane_mock_host_t *host,
    const uint8_t *path_ptr, size_t path_len,
    bool has_status_code,
    int32_t status_code,
    const uint8_t *msg_ptr, size_t msg_len,
    bool is_offline
);

crane_mock_status fyre_host_register_stylesheet(
    crane_mock_host_t *host,
    const uint8_t *path_ptr, size_t path_len,
    const uint8_t *ct_ptr, size_t ct_len,
    const uint8_t *body_ptr, size_t body_len,
    bool offline_cached
);

crane_mock_status fyre_host_register_failing_stylesheet(
    crane_mock_host_t *host,
    const uint8_t *path_ptr, size_t path_len,
    int32_t status_code,
    const uint8_t *msg_ptr, size_t msg_len
);

void fyre_host_unregister_stylesheet(
    crane_mock_host_t *host,
    const uint8_t *path_ptr, size_t path_len
);

crane_mock_status fyre_host_create_tab(
    crane_mock_host_t *host,
    const uint8_t *url_ptr, size_t url_len,
    crane_tab_id *out_tab_id
);

void fyre_host_navigate(
    crane_mock_host_t *host,
    crane_tab_id tab_id,
    const uint8_t *url_ptr, size_t url_len
);

void fyre_host_dispatch_input(
    crane_mock_host_t *host,
    crane_tab_id tab_id,
    const uint8_t *wire_ptr, size_t wire_len
);

void fyre_host_respond_dialog(
    crane_mock_host_t *host,
    uint64_t request_id,
    const uint8_t *wire_ptr, size_t wire_len
);

crane_mock_status fyre_host_load_vml_ex(
    crane_mock_host_t *host,
    crane_tab_id tab_id,
    const uint8_t *url_ptr, size_t url_len,
    const uint8_t *vml_ptr, size_t vml_len,
    uint8_t presentation_hint,
    crane_owned_bytes_t *out_commit_wire
);

crane_mock_status fyre_host_emit_ops(
    crane_mock_host_t *host,
    crane_tab_id tab_id,
    const uint8_t *ops_ptr, size_t ops_len,
    bool has_explicit_sequence,
    uint64_t explicit_sequence,
    crane_owned_bytes_t *out_commit_wire
);

void fyre_host_emit_dialog(
    crane_mock_host_t *host,
    const uint8_t *dlg_ptr, size_t dlg_len
);

void fyre_host_set_client_profile(
    crane_mock_host_t *host,
    const uint8_t *prof_ptr, size_t prof_len
);

void fyre_host_set_dialect_capabilities(
    crane_mock_host_t *host,
    const uint8_t *caps_ptr, size_t caps_len,
    bool has_probe,
    uintptr_t probe_handle
);

crane_mock_status fyre_wire_to_json(
    uint32_t kind,
    const uint8_t *wire_ptr, size_t wire_len,
    crane_owned_bytes_t *out_json
);

crane_mock_status fyre_host_register_dialect_manifest(
    crane_mock_host_t *host,
    const uint8_t *manifest_ptr, size_t manifest_len
);

void fyre_host_set_capability_hook(crane_mock_host_t *host, uintptr_t hook_handle);

crane_mock_status fyre_host_invoke_capability(
    crane_mock_host_t *host,
    const uint8_t *cap_ptr, size_t cap_len,
    const uint8_t *meth_ptr, size_t meth_len,
    const uint8_t *pay_ptr, size_t pay_len,
    crane_owned_bytes_t *out_result_json
);

void fyre_host_set_native_function_hook(crane_mock_host_t *host, uintptr_t hook_handle);

crane_mock_status fyre_host_invoke_native_function(
    crane_mock_host_t *host,
    crane_tab_id tab_id,
    crane_node_id node_id,
    const uint8_t *fn_ptr, size_t fn_len,
    const uint8_t *arg_ptr, size_t arg_len,
    crane_owned_bytes_t *out_result_json
);

crane_mock_status fyre_host_start_devtools(
    crane_mock_host_t *host,
    const uint8_t *opts_ptr, size_t opts_len,
    crane_owned_bytes_t *out_info_wire
);

void fyre_host_register_capability_id(
    crane_mock_host_t *host,
    const uint8_t *id_ptr, size_t id_len
);

void fyre_host_unregister_capability_id(
    crane_mock_host_t *host,
    const uint8_t *id_ptr, size_t id_len
);

void fyre_host_set_network_reachability(
    crane_mock_host_t *host,
    const uint8_t *wire_ptr, size_t wire_len
);

void fyre_host_set_preferences(
    crane_mock_host_t *host,
    const uint8_t *wire_ptr, size_t wire_len
);

void fyre_host_emit_console(
    crane_mock_host_t *host,
    uint8_t level,
    const uint8_t *msg_ptr, size_t msg_len
);

void fyre_host_emit_navigation(
    crane_mock_host_t *host,
    const uint8_t *nav_ptr, size_t nav_len
);

void fyre_host_emit_font_face(
    crane_mock_host_t *host,
    const uint8_t *ff_ptr, size_t ff_len
);

void fyre_host_set_css_env(
    crane_mock_host_t *host,
    crane_tab_id tab_id,
    const uint8_t *env_ptr, size_t env_len
);

void fyre_geometry_update_node(
    crane_geometry_t *g,
    crane_node_id node_id,
    crane_rect_t frame,
    bool is_rendered,
    int64_t z_order,
    bool has_scroll,
    crane_scroll_metrics_t scroll,
    bool has_rendered_text,
    const uint8_t *txt_ptr, size_t txt_len
);
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"runtime/cgo"
	"sync/atomic"
	"unsafe"
)

var (
	cgoRecoveredPanics atomic.Uint64
	cgoActiveHandles   atomic.Int64
)

func newTrackedHandle(v any) cgo.Handle {
	cgoActiveHandles.Add(1)
	return cgo.NewHandle(v)
}

func deleteTrackedHandle(h cgo.Handle) {
	if h == 0 {
		return
	}
	h.Delete()
	cgoActiveHandles.Add(-1)
}

// ActiveCgoHandles returns the number of currently live cgo.Handle entries
// owned by the crane-mock bridge (must return to 0 after hosts/engines close).
func ActiveCgoHandles() int64 {
	return cgoActiveHandles.Load()
}

// CgoRecoveredPanicCount returns the number of Go panics safely recovered at
// the cgo //export callback boundary without crashing the process or terminal.
func CgoRecoveredPanicCount() uint64 {
	return cgoRecoveredPanics.Load()
}

func recoverCgoErrorJSON(callback string, r any) C.crane_owned_bytes_t {
	cgoRecoveredPanics.Add(1)
	out, err := json.Marshal(map[string]string{
		"error": fmt.Sprintf("FYRE-BRIDGE-PANIC: %s recovered panic: %v", callback, r),
	})
	if err != nil || len(out) == 0 {
		return C.crane_owned_bytes_t{}
	}
	p, l := bytesArg(out)
	return C.fyre_alloc_and_copy(p, l)
}

// Callback function types stored inside runtime/cgo.Handle.
type (
	cgoEventCallback        func(kind uint32, tabID TabID, payload []byte)
	cgoDynamicRouteCallback func(url, acceptHeader string, parsedProfileWire []byte) string
	cgoSupportsProbeFunc    func(stmt string) bool
	cgoInputHookCallback    func(tabID TabID, inputWire []byte)
	cgoDialogHookCallback   func(requestID uint64, responseWire []byte)
	cgoCapabilityCallback   func(capID, method, payloadJSON string) string
	cgoNativeFuncCallback   func(tabID TabID, nodeID NodeID, fnName, argJSON string) string
)

func bytesArg(b []byte) (*C.uint8_t, C.size_t) {
	if len(b) == 0 {
		return nil, 0
	}
	return (*C.uint8_t)(unsafe.Pointer(&b[0])), C.size_t(len(b))
}

func stringArg(s string) (*C.uint8_t, C.size_t) {
	if len(s) == 0 {
		return nil, 0
	}
	return (*C.uint8_t)(unsafe.Pointer(unsafe.StringData(s))), C.size_t(len(s))
}

func ownedBytesToGo(ob C.crane_owned_bytes_t) []byte {
	defer C.crane_bytes_free(ob)
	if ob.ptr == nil || ob.len == 0 {
		return nil
	}
	src := unsafe.Slice((*byte)(unsafe.Pointer(ob.ptr)), int(ob.len))
	out := make([]byte, len(src))
	copy(out, src)
	return out
}

func ownedBytesToString(ob C.crane_owned_bytes_t) string {
	defer C.crane_bytes_free(ob)
	if ob.ptr == nil || ob.len == 0 {
		return ""
	}
	src := unsafe.Slice((*byte)(unsafe.Pointer(ob.ptr)), int(ob.len))
	return string(src)
}

func borrowedBytesToGo(ptr *C.uint8_t, n C.size_t) []byte {
	if ptr == nil || n == 0 {
		return nil
	}
	src := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int(n))
	out := make([]byte, len(src))
	copy(out, src)
	return out
}

func borrowedBytesToString(ptr *C.uint8_t, n C.size_t) string {
	if ptr == nil || n == 0 {
		return ""
	}
	src := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int(n))
	return string(src)
}

// ---- Exported C Trampoline Targets ----

//export goCraneOnEvent
func goCraneOnEvent(handle C.uintptr_t, kind C.uint32_t, tabID C.uint64_t, ptr *C.uint8_t, n C.size_t) {
	defer func() {
		if r := recover(); r != nil {
			cgoRecoveredPanics.Add(1)
		}
	}()
	if handle == 0 {
		return
	}
	cb, ok := cgo.Handle(handle).Value().(cgoEventCallback)
	if !ok || cb == nil {
		return
	}
	cb(uint32(kind), TabID(tabID), borrowedBytesToGo(ptr, n))
}

//export goCraneDynamicRoute
func goCraneDynamicRoute(
	handle C.uintptr_t,
	urlPtr *C.uint8_t, urlLen C.size_t,
	acceptPtr *C.uint8_t, acceptLen C.size_t,
	profPtr *C.uint8_t, profLen C.size_t,
) (ret C.crane_owned_bytes_t) {
	defer func() {
		if r := recover(); r != nil {
			cgoRecoveredPanics.Add(1)
			ret = C.crane_owned_bytes_t{}
		}
	}()
	if handle == 0 {
		return C.crane_owned_bytes_t{}
	}
	cb, ok := cgo.Handle(handle).Value().(cgoDynamicRouteCallback)
	if !ok || cb == nil {
		return C.crane_owned_bytes_t{}
	}
	body := cb(
		borrowedBytesToString(urlPtr, urlLen),
		borrowedBytesToString(acceptPtr, acceptLen),
		borrowedBytesToGo(profPtr, profLen),
	)
	if len(body) == 0 {
		return C.crane_owned_bytes_t{}
	}
	p, l := stringArg(body)
	return C.fyre_alloc_and_copy(p, l)
}

//export goCraneSupportsProbe
func goCraneSupportsProbe(handle C.uintptr_t, stmtPtr *C.uint8_t, stmtLen C.size_t) (ret C.bool) {
	defer func() {
		if r := recover(); r != nil {
			cgoRecoveredPanics.Add(1)
			ret = C.bool(false)
		}
	}()
	if handle == 0 {
		return C.bool(false)
	}
	fn, ok := cgo.Handle(handle).Value().(cgoSupportsProbeFunc)
	if !ok || fn == nil {
		return C.bool(false)
	}
	return C.bool(fn(borrowedBytesToString(stmtPtr, stmtLen)))
}

//export goCraneDestroyHandle
func goCraneDestroyHandle(handle C.uintptr_t) {
	defer func() {
		if r := recover(); r != nil {
			cgoRecoveredPanics.Add(1)
		}
	}()
	if handle != 0 {
		deleteTrackedHandle(cgo.Handle(handle))
	}
}

//export goCraneOnInput
func goCraneOnInput(handle C.uintptr_t, tabID C.uint64_t, ptr *C.uint8_t, n C.size_t) {
	defer func() {
		if r := recover(); r != nil {
			cgoRecoveredPanics.Add(1)
		}
	}()
	if handle == 0 {
		return
	}
	cb, ok := cgo.Handle(handle).Value().(cgoInputHookCallback)
	if !ok || cb == nil {
		return
	}
	cb(TabID(tabID), borrowedBytesToGo(ptr, n))
}

//export goCraneOnDialog
func goCraneOnDialog(handle C.uintptr_t, requestID C.uint64_t, ptr *C.uint8_t, n C.size_t) {
	defer func() {
		if r := recover(); r != nil {
			cgoRecoveredPanics.Add(1)
		}
	}()
	if handle == 0 {
		return
	}
	cb, ok := cgo.Handle(handle).Value().(cgoDialogHookCallback)
	if !ok || cb == nil {
		return
	}
	cb(uint64(requestID), borrowedBytesToGo(ptr, n))
}

//export goCraneInvokeCapability
func goCraneInvokeCapability(
	handle C.uintptr_t,
	capPtr *C.uint8_t, capLen C.size_t,
	methPtr *C.uint8_t, methLen C.size_t,
	payPtr *C.uint8_t, payLen C.size_t,
) (ret C.crane_owned_bytes_t) {
	defer func() {
		if r := recover(); r != nil {
			ret = recoverCgoErrorJSON("goCraneInvokeCapability", r)
		}
	}()
	if handle == 0 {
		return C.crane_owned_bytes_t{}
	}
	cb, ok := cgo.Handle(handle).Value().(cgoCapabilityCallback)
	if !ok || cb == nil {
		return C.crane_owned_bytes_t{}
	}
	res := cb(
		borrowedBytesToString(capPtr, capLen),
		borrowedBytesToString(methPtr, methLen),
		borrowedBytesToString(payPtr, payLen),
	)
	if len(res) == 0 {
		return C.crane_owned_bytes_t{}
	}
	p, l := stringArg(res)
	return C.fyre_alloc_and_copy(p, l)
}

//export goCraneInvokeNativeFunction
func goCraneInvokeNativeFunction(
	handle C.uintptr_t,
	tabID C.uint64_t,
	nodeID C.uint64_t,
	fnPtr *C.uint8_t, fnLen C.size_t,
	argPtr *C.uint8_t, argLen C.size_t,
) (ret C.crane_owned_bytes_t) {
	defer func() {
		if r := recover(); r != nil {
			ret = recoverCgoErrorJSON("goCraneInvokeNativeFunction", r)
		}
	}()
	if handle == 0 {
		return C.crane_owned_bytes_t{}
	}
	cb, ok := cgo.Handle(handle).Value().(cgoNativeFuncCallback)
	if !ok || cb == nil {
		return C.crane_owned_bytes_t{}
	}
	res := cb(
		TabID(tabID),
		NodeID(nodeID),
		borrowedBytesToString(fnPtr, fnLen),
		borrowedBytesToString(argPtr, argLen),
	)
	if len(res) == 0 {
		return C.crane_owned_bytes_t{}
	}
	p, l := stringArg(res)
	return C.fyre_alloc_and_copy(p, l)
}

// ---- Stateless Engine Wrappers ----

func craneMockVersion() string {
	return C.GoString(C.crane_mock_version())
}

func craneAcceptFormat(profile wireClientProfile) (string, bool) {
	enc := newWireEncoder(256)
	enc.writeClientProfile(profile)
	p, l := bytesArg(enc.bytes())
	var out C.crane_owned_bytes_t
	st := C.fyre_accept_format(p, l, &out)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(out)
		return "", false
	}
	return ownedBytesToString(out), true
}

func craneAcceptParseDetailed(header, dialectFilter string) (wireClientProfile, float64, bool) {
	hp, hl := stringArg(header)
	fp, fl := stringArg(dialectFilter)
	var outWire C.crane_owned_bytes_t
	var quality C.double
	st := C.fyre_accept_parse_detailed(hp, hl, fp, fl, &outWire, &quality)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(outWire)
		return wireClientProfile{}, 0, false
	}
	raw := ownedBytesToGo(outWire)
	prof, err := newWireDecoder(raw).readClientProfile()
	if err != nil {
		return wireClientProfile{}, 0, false
	}
	return prof, float64(quality), true
}

func craneVMLParseEx(vml string, nextNodeID *NodeID, extractEnvelope bool) ([]byte, string, int, int, C.crane_mock_status) {
	vp, vl := stringArg(vml)
	var nid C.crane_node_id
	if nextNodeID != nil {
		nid = C.crane_node_id(*nextNodeID)
	} else {
		nid = 1
	}
	var outWire C.crane_owned_bytes_t
	var outErr C.crane_owned_bytes_t
	var errLine C.uint32_t
	var errCol C.uint32_t
	st := C.fyre_vml_parse_ex(vp, vl, &nid, C.bool(extractEnvelope), &outWire, &outErr, &errLine, &errCol)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(outWire)
		errMsg := ownedBytesToString(outErr)
		return nil, errMsg, int(errLine), int(errCol), st
	}
	C.crane_bytes_free(outErr)
	if nextNodeID != nil {
		*nextNodeID = NodeID(nid)
	}
	return ownedBytesToGo(outWire), "", 0, 0, st
}

func craneVMLSerialize(node *wireSubtreeNode) (string, bool) {
	enc := newWireEncoder(512)
	enc.writeSubtreeNode(node)
	p, l := bytesArg(enc.bytes())
	var out C.crane_owned_bytes_t
	st := C.fyre_vml_serialize(p, l, &out)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(out)
		return "", false
	}
	return ownedBytesToString(out), true
}

func craneVSSStripComments(css string) string {
	p, l := stringArg(css)
	var out C.crane_owned_bytes_t
	st := C.fyre_vss_strip_comments(p, l, &out)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(out)
		return css
	}
	return ownedBytesToString(out)
}

func craneVSSResolveURLEx(rawURL, baseURL string, allowDataScheme bool) (string, bool) {
	rp, rl := stringArg(rawURL)
	bp, bl := stringArg(baseURL)
	var out C.crane_owned_bytes_t
	st := C.fyre_vss_resolve_url_ex(rp, rl, bp, bl, C.bool(allowDataScheme), &out)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(out)
		return "", false
	}
	return ownedBytesToString(out), true
}

func craneVSSParse(css, baseURL string) (wireVSSParsedStylesheet, bool) {
	cp, cl := stringArg(css)
	bp, bl := stringArg(baseURL)
	var out C.crane_owned_bytes_t
	st := C.fyre_vss_parse(cp, cl, bp, bl, &out)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(out)
		return wireVSSParsedStylesheet{}, false
	}
	raw := ownedBytesToGo(out)
	res, err := newWireDecoder(raw).readVSSParsedStylesheet()
	if err != nil {
		return wireVSSParsedStylesheet{}, false
	}
	return res, true
}

func craneVSSParseInlineStyle(styleText string) (wireVSSInlineStyleResult, bool) {
	sp, sl := stringArg(styleText)
	var out C.crane_owned_bytes_t
	st := C.fyre_vss_parse_inline_style(sp, sl, &out)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(out)
		return wireVSSInlineStyleResult{}, false
	}
	raw := ownedBytesToGo(out)
	res, err := newWireDecoder(raw).readVSSInlineStyleResult()
	if err != nil {
		return wireVSSInlineStyleResult{}, false
	}
	return res, true
}

func craneVSSResolve(req *wireVSSResolveRequest, probe cgoSupportsProbeFunc) (wireVSSResolveResult, bool) {
	enc := newWireEncoder(1024)
	enc.writeVSSResolveRequest(req)
	p, l := bytesArg(enc.bytes())

	var handle cgo.Handle
	hasProbe := probe != nil
	if hasProbe {
		handle = newTrackedHandle(probe)
		defer deleteTrackedHandle(handle)
	}

	var out C.crane_owned_bytes_t
	st := C.fyre_vss_resolve(p, l, C.bool(hasProbe), C.uintptr_t(handle), &out)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(out)
		return wireVSSResolveResult{}, false
	}
	raw := ownedBytesToGo(out)
	res, err := newWireDecoder(raw).readVSSResolveResult()
	if err != nil {
		return wireVSSResolveResult{}, false
	}
	return res, true
}

// ---- Stateful Mock Host Wrappers ----

type craneHostPtr = *C.crane_mock_host_t

const (
	craneEventRenderCommit      uint32 = C.CRANE_EVENT_RENDER_COMMIT
	craneEventNavigation        uint32 = C.CRANE_EVENT_NAVIGATION
	craneEventDialogRequest     uint32 = C.CRANE_EVENT_DIALOG_REQUEST
	craneEventConsole           uint32 = C.CRANE_EVENT_CONSOLE
	craneEventNavigationFailure uint32 = C.CRANE_EVENT_NAVIGATION_FAILURE
	craneEventConnectionState   uint32 = C.CRANE_EVENT_CONNECTION_STATE
	craneEventFontFace          uint32 = C.CRANE_EVENT_FONT_FACE
)

const (
	craneQuerySummary              uint32 = C.CRANE_QUERY_SUMMARY
	craneQueryOpenTabs             uint32 = C.CRANE_QUERY_OPEN_TABS
	craneQueryTabTree              uint32 = C.CRANE_QUERY_TAB_TREE
	craneQueryTabHistory           uint32 = C.CRANE_QUERY_TAB_HISTORY
	craneQueryLastAcceptHeader     uint32 = C.CRANE_QUERY_LAST_ACCEPT_HEADER
	craneQueryRecordedInputs       uint32 = C.CRANE_QUERY_RECORDED_INPUTS
	craneQueryRecordedNavs         uint32 = C.CRANE_QUERY_RECORDED_NAVS
	craneQueryRecordedDialogs      uint32 = C.CRANE_QUERY_RECORDED_DIALOGS
	craneQueryRecordedProfiles     uint32 = C.CRANE_QUERY_RECORDED_PROFILES
	craneQueryRecordedReachability uint32 = C.CRANE_QUERY_RECORDED_REACHABILITY
	craneQueryRecordedPrefs        uint32 = C.CRANE_QUERY_RECORDED_PREFS
	craneQueryRecordedMemory       uint32 = C.CRANE_QUERY_RECORDED_MEMORY
	craneQueryCapabilityIDs        uint32 = C.CRANE_QUERY_CAPABILITY_IDS
	craneQueryDialectManifest      uint32 = C.CRANE_QUERY_DIALECT_MANIFEST
	craneQueryDevToolsInfo         uint32 = C.CRANE_QUERY_DEVTOOLS_INFO
)

func craneHostCreate(mode uint32, dialect string, onEvent cgoEventCallback) (craneHostPtr, cgo.Handle) {
	var handle cgo.Handle
	if onEvent != nil {
		handle = newTrackedHandle(onEvent)
	}
	dp, dl := stringArg(dialect)
	host := C.fyre_host_create(C.uint32_t(mode), dp, dl, C.uintptr_t(handle))
	if host == nil && handle != 0 {
		deleteTrackedHandle(handle)
		return nil, 0
	}
	return host, handle
}

func craneHostStart(host craneHostPtr) bool {
	return C.crane_mock_host_start(host) == C.CRANE_MOCK_OK
}

func craneHostClearDelegate(host craneHostPtr) {
	C.fyre_host_clear_delegate(host)
}

func craneHostShutdown(host craneHostPtr) {
	C.crane_mock_host_shutdown(host)
}

func craneHostDestroy(host craneHostPtr) {
	C.crane_mock_host_destroy(host)
}

func craneHostSetInputHook(host craneHostPtr, hook cgoInputHookCallback) {
	if hook == nil {
		C.fyre_host_set_input_hook(host, 0)
		return
	}
	h := newTrackedHandle(hook)
	C.fyre_host_set_input_hook(host, C.uintptr_t(h))
}

func craneHostSetDialogHook(host craneHostPtr, hook cgoDialogHookCallback) {
	if hook == nil {
		C.fyre_host_set_dialog_hook(host, 0)
		return
	}
	h := newTrackedHandle(hook)
	C.fyre_host_set_dialog_hook(host, C.uintptr_t(h))
}

func craneHostRegisterRoute(host craneHostPtr, path, vml string, offlineCached bool) bool {
	pp, pl := stringArg(path)
	vp, vl := stringArg(vml)
	return C.fyre_host_register_route(host, pp, pl, vp, vl, C.bool(offlineCached)) == C.CRANE_MOCK_OK
}

func craneHostRegisterDynamicRoute(host craneHostPtr, path string, handler cgoDynamicRouteCallback, offlineCached bool) bool {
	pp, pl := stringArg(path)
	h := newTrackedHandle(handler)
	// On error, C invokes destroy_ctx (which deletes h); on success, C owns h until eviction/destroy.
	return C.fyre_host_register_dynamic_route(host, pp, pl, C.uintptr_t(h), C.bool(offlineCached)) == C.CRANE_MOCK_OK
}

func craneHostRegisterFailingRoute(host craneHostPtr, path string, hasCode bool, code int32, msg string, isOffline bool) bool {
	pp, pl := stringArg(path)
	mp, ml := stringArg(msg)
	return C.fyre_host_register_failing_route(host, pp, pl, C.bool(hasCode), C.int32_t(code), mp, ml, C.bool(isOffline)) == C.CRANE_MOCK_OK
}

func craneHostRegisterStylesheet(host craneHostPtr, path, contentType, body string, offlineCached bool) bool {
	pp, pl := stringArg(path)
	cp, cl := stringArg(contentType)
	bp, bl := stringArg(body)
	return C.fyre_host_register_stylesheet(host, pp, pl, cp, cl, bp, bl, C.bool(offlineCached)) == C.CRANE_MOCK_OK
}

func craneHostRegisterFailingStylesheet(host craneHostPtr, path string, statusCode int32, msg string) bool {
	pp, pl := stringArg(path)
	mp, ml := stringArg(msg)
	return C.fyre_host_register_failing_stylesheet(host, pp, pl, C.int32_t(statusCode), mp, ml) == C.CRANE_MOCK_OK
}

func craneHostUnregisterStylesheet(host craneHostPtr, path string) {
	pp, pl := stringArg(path)
	C.fyre_host_unregister_stylesheet(host, pp, pl)
}

func craneHostSetSimulatedOffline(host craneHostPtr, offline bool) {
	C.crane_mock_host_set_simulated_offline(host, C.bool(offline))
}

func craneHostIsSimulatedOffline(host craneHostPtr) bool {
	return bool(C.crane_mock_host_is_simulated_offline(host))
}

func craneHostCreateTab(host craneHostPtr, initialURL string) (TabID, bool) {
	up, ul := stringArg(initialURL)
	var tid C.crane_tab_id
	if C.fyre_host_create_tab(host, up, ul, &tid) != C.CRANE_MOCK_OK {
		return 0, false
	}
	return TabID(tid), true
}

func craneHostCloseTab(host craneHostPtr, tabID TabID) {
	C.crane_mock_host_close_tab(host, C.crane_tab_id(tabID))
}

func craneHostNavigate(host craneHostPtr, tabID TabID, url string) {
	up, ul := stringArg(url)
	C.fyre_host_navigate(host, C.crane_tab_id(tabID), up, ul)
}

func craneHostReload(host craneHostPtr, tabID TabID) {
	C.crane_mock_host_reload(host, C.crane_tab_id(tabID))
}

func craneHostGoHistory(host craneHostPtr, tabID TabID, delta int64) {
	C.crane_mock_host_go_history(host, C.crane_tab_id(tabID), C.int64_t(delta))
}

func craneHostLoadVMLEx(host craneHostPtr, tabID TabID, url, vml string, hint uint8) C.crane_mock_status {
	up, ul := stringArg(url)
	vp, vl := stringArg(vml)
	return C.fyre_host_load_vml_ex(host, C.crane_tab_id(tabID), up, ul, vp, vl, C.uint8_t(hint), nil)
}

func craneHostAllocateNodeIDs(host craneHostPtr, tabID TabID, count uint64) (NodeID, bool) {
	var base C.crane_node_id
	if C.crane_mock_host_allocate_node_ids(host, C.crane_tab_id(tabID), C.uint64_t(count), &base) != C.CRANE_MOCK_OK {
		return 0, false
	}
	return NodeID(base), true
}

func craneHostEmitOps(host craneHostPtr, tabID TabID, ops []wireRenderOp) ([]byte, C.crane_mock_status) {
	return craneHostEmitOpsEx(host, tabID, ops, false, 0)
}

func craneHostEmitOpsEx(host craneHostPtr, tabID TabID, ops []wireRenderOp, hasSeq bool, seq uint64) ([]byte, C.crane_mock_status) {
	enc := newWireEncoder(256)
	enc.writeOpsList(ops)
	p, l := bytesArg(enc.bytes())
	var out C.crane_owned_bytes_t
	st := C.fyre_host_emit_ops(host, C.crane_tab_id(tabID), p, l, C.bool(hasSeq), C.uint64_t(seq), &out)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(out)
		return nil, st
	}
	return ownedBytesToGo(out), st
}

func craneHostDispatchInput(host craneHostPtr, tabID TabID, ev wireInputEvent) {
	enc := newWireEncoder(64)
	enc.writeInputEvent(ev)
	p, l := bytesArg(enc.bytes())
	C.fyre_host_dispatch_input(host, C.crane_tab_id(tabID), p, l)
}

func craneHostEmitDialog(host craneHostPtr, req wireDialogRequest) {
	enc := newWireEncoder(128)
	enc.writeDialogRequest(req)
	p, l := bytesArg(enc.bytes())
	C.fyre_host_emit_dialog(host, p, l)
}

func craneHostRespondDialog(host craneHostPtr, requestID uint64, resp wireDialogResponse) {
	enc := newWireEncoder(64)
	enc.writeDialogResponse(resp)
	p, l := bytesArg(enc.bytes())
	C.fyre_host_respond_dialog(host, C.uint64_t(requestID), p, l)
}

func craneHostSetClientProfile(host craneHostPtr, prof wireClientProfile) {
	enc := newWireEncoder(256)
	enc.writeClientProfile(prof)
	p, l := bytesArg(enc.bytes())
	C.fyre_host_set_client_profile(host, p, l)
}

func craneHostSetDialectCapabilities(host craneHostPtr, caps wireDialectCapabilities, probe cgoSupportsProbeFunc) {
	enc := newWireEncoder(256)
	enc.writeDialectCapabilities(caps)
	p, l := bytesArg(enc.bytes())
	var handle cgo.Handle
	hasProbe := probe != nil
	if hasProbe {
		handle = newTrackedHandle(probe)
	}
	C.fyre_host_set_dialect_capabilities(host, p, l, C.bool(hasProbe), C.uintptr_t(handle))
}

func craneHostQuery(host craneHostPtr, kind uint32, tabID TabID) ([]byte, C.crane_mock_status) {
	var out C.crane_owned_bytes_t
	st := C.crane_mock_host_query(host, C.uint32_t(kind), C.crane_tab_id(tabID), &out)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(out)
		return nil, st
	}
	return ownedBytesToGo(out), st
}

// WireToJSON formats a `FYRE_WIRE_V1` payload into human-readable JSON via
// `crane_wire_to_json` (supports WireKindSubtreeNode..WireKindDialectManifest).
func WireToJSON(kind uint32, wire []byte) (string, bool) {
	p, l := bytesArg(wire)
	var out C.crane_owned_bytes_t
	st := C.fyre_wire_to_json(C.uint32_t(kind), p, l, &out)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(out)
		return "", false
	}
	return ownedBytesToString(out), true
}

// CraneMockVersion returns the linked Zig `crane-mock` static library version (e.g. "0.2.0").
func CraneMockVersion() string {
	return craneMockVersion()
}

// ---- v0.2.0 Host Wrappers (Manifest, Capabilities, Native Functions, DevTools, Maintenance) ----

func craneHostRegisterDialectManifest(host craneHostPtr, manifest DialectManifest) C.crane_mock_status {
	raw := EncodeDialectManifest(manifest)
	p, l := bytesArg(raw)
	return C.fyre_host_register_dialect_manifest(host, p, l)
}

func craneHostSetCapabilityHook(host craneHostPtr, hook cgoCapabilityCallback) {
	if hook == nil {
		C.fyre_host_set_capability_hook(host, 0)
		return
	}
	h := newTrackedHandle(hook)
	C.fyre_host_set_capability_hook(host, C.uintptr_t(h))
}

func craneHostInvokeCapability(host craneHostPtr, capID, method, payloadJSON string) (string, C.crane_mock_status) {
	cp, cl := stringArg(capID)
	mp, ml := stringArg(method)
	pp, pl := stringArg(payloadJSON)
	var out C.crane_owned_bytes_t
	st := C.fyre_host_invoke_capability(host, cp, cl, mp, ml, pp, pl, &out)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(out)
		return "", st
	}
	return ownedBytesToString(out), st
}

func craneHostSetNativeFunctionHook(host craneHostPtr, hook cgoNativeFuncCallback) {
	if hook == nil {
		C.fyre_host_set_native_function_hook(host, 0)
		return
	}
	h := newTrackedHandle(hook)
	C.fyre_host_set_native_function_hook(host, C.uintptr_t(h))
}

func craneHostInvokeNativeFunction(host craneHostPtr, tabID TabID, nodeID NodeID, fnName, argJSON string) (string, C.crane_mock_status) {
	fp, fl := stringArg(fnName)
	ap, al := stringArg(argJSON)
	var out C.crane_owned_bytes_t
	st := C.fyre_host_invoke_native_function(host, C.crane_tab_id(tabID), C.crane_node_id(nodeID), fp, fl, ap, al, &out)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(out)
		return "", st
	}
	return ownedBytesToString(out), st
}

func craneHostStartDevTools(host craneHostPtr, opts DevToolsOptions) (DevToolsInfo, C.crane_mock_status) {
	enc := newWireEncoder(64)
	enc.writeDevToolsOptions(opts)
	p, l := bytesArg(enc.bytes())
	var out C.crane_owned_bytes_t
	st := C.fyre_host_start_devtools(host, p, l, &out)
	if st != C.CRANE_MOCK_OK {
		C.crane_bytes_free(out)
		return DevToolsInfo{}, st
	}
	raw := ownedBytesToGo(out)
	info, err := newWireDecoder(raw).readDevToolsInfo()
	if err != nil {
		return DevToolsInfo{}, C.CRANE_MOCK_ERR_PARSE_FAILED
	}
	return info, st
}

func craneHostStopDevTools(host craneHostPtr) {
	C.crane_mock_host_stop_devtools(host)
}

func craneHostRequestResync(host craneHostPtr, tabID TabID) {
	C.crane_mock_host_request_resync(host, C.crane_tab_id(tabID))
}

func craneHostSetPreferences(host craneHostPtr, prefs UserPreferences) {
	enc := newWireEncoder(16)
	enc.writeUserPreferences(prefs)
	p, l := bytesArg(enc.bytes())
	C.fyre_host_set_preferences(host, p, l)
}

func craneHostNotifyMemoryPressure(host craneHostPtr, level MemoryPressureLevel) {
	C.crane_mock_host_notify_memory_pressure(host, C.uint8_t(level))
}

func craneHostFlushStorage(host craneHostPtr) {
	C.crane_mock_host_flush_storage(host)
}

func craneHostRegisterCapabilityID(host craneHostPtr, id string) {
	p, l := stringArg(id)
	C.fyre_host_register_capability_id(host, p, l)
}

func craneHostUnregisterCapabilityID(host craneHostPtr, id string) {
	p, l := stringArg(id)
	C.fyre_host_unregister_capability_id(host, p, l)
}

func craneHostSetNetworkReachability(host craneHostPtr, state ReachabilityState) {
	enc := newWireEncoder(32)
	enc.writeReachability(state)
	p, l := bytesArg(enc.bytes())
	C.fyre_host_set_network_reachability(host, p, l)
}

func craneHostSetViewport(host craneHostPtr, tabID TabID, metrics ViewportMetrics) {
	cm := C.crane_viewport_metrics_t{
		width:           C.double(metrics.Width),
		height:          C.double(metrics.Height),
		scale_factor:    C.double(metrics.ScaleFactor),
		refresh_rate_hz: C.double(metrics.RefreshRateHz),
	}
	C.crane_mock_host_set_viewport(host, C.crane_tab_id(tabID), cm)
}

func craneHostSetVisibility(host craneHostPtr, tabID TabID, visible bool) {
	C.crane_mock_host_set_visibility(host, C.crane_tab_id(tabID), C.bool(visible))
}

func craneHostEmitConsole(host craneHostPtr, level ConsoleLevel, message string) {
	p, l := stringArg(message)
	C.fyre_host_emit_console(host, C.uint8_t(level), p, l)
}

func craneHostEmitNavigation(host craneHostPtr, nav wireNavigationEvent) {
	enc := newWireEncoder(128)
	enc.writeNavigationEvent(nav)
	p, l := bytesArg(enc.bytes())
	C.fyre_host_emit_navigation(host, p, l)
}

func craneHostEmitFontFace(host craneHostPtr, ff FontFacePayload) {
	raw := EncodeFontFacePayloadWire(ff)
	p, l := bytesArg(raw)
	C.fyre_host_emit_font_face(host, p, l)
}

func craneHostSetCSSEnv(host craneHostPtr, tabID TabID, env CSSEnv) {
	raw := EncodeCSSEnvWire(env)
	p, l := bytesArg(raw)
	C.fyre_host_set_css_env(host, C.crane_tab_id(tabID), p, l)
}

// ---- GeometrySnapshot Wrappers (All 14 crane_geometry_* Functions) ----

type craneGeometryPtr = *C.crane_geometry_t

func craneGeometryCreate() craneGeometryPtr {
	return C.crane_geometry_create()
}

func craneGeometryDestroy(g craneGeometryPtr) {
	C.crane_geometry_destroy(g)
}

func craneGeometryReset(g craneGeometryPtr) {
	C.crane_geometry_reset(g)
}

func craneGeometryUpdateNode(
	g craneGeometryPtr,
	nodeID NodeID,
	frame Rect,
	isRendered bool,
	zOrder int64,
	hasScroll bool,
	scroll ScrollMetrics,
	hasRenderedText bool,
	renderedText string,
) {
	cf := C.crane_rect_t{
		x:      C.double(frame.X),
		y:      C.double(frame.Y),
		width:  C.double(frame.Width),
		height: C.double(frame.Height),
	}
	cs := C.crane_scroll_metrics_t{
		offset_x:        C.double(scroll.OffsetX),
		offset_y:        C.double(scroll.OffsetY),
		content_width:   C.double(scroll.ContentWidth),
		content_height:  C.double(scroll.ContentHeight),
		viewport_width:  C.double(scroll.ViewportWidth),
		viewport_height: C.double(scroll.ViewportHeight),
	}
	tp, tl := stringArg(renderedText)
	C.fyre_geometry_update_node(
		g,
		C.crane_node_id(nodeID),
		cf,
		C.bool(isRendered),
		C.int64_t(zOrder),
		C.bool(hasScroll),
		cs,
		C.bool(hasRenderedText),
		tp, tl,
	)
}

func craneGeometryUpdateScroll(g craneGeometryPtr, nodeID NodeID, metrics ScrollMetrics) {
	cs := C.crane_scroll_metrics_t{
		offset_x:        C.double(metrics.OffsetX),
		offset_y:        C.double(metrics.OffsetY),
		content_width:   C.double(metrics.ContentWidth),
		content_height:  C.double(metrics.ContentHeight),
		viewport_width:  C.double(metrics.ViewportWidth),
		viewport_height: C.double(metrics.ViewportHeight),
	}
	C.crane_geometry_update_scroll(g, C.crane_node_id(nodeID), cs)
}

func craneGeometryRemoveNode(g craneGeometryPtr, nodeID NodeID) {
	C.crane_geometry_remove_node(g, C.crane_node_id(nodeID))
}

func craneGeometryUpdateViewport(g craneGeometryPtr, viewport ViewportMetrics) {
	cv := C.crane_viewport_metrics_t{
		width:           C.double(viewport.Width),
		height:          C.double(viewport.Height),
		scale_factor:    C.double(viewport.ScaleFactor),
		refresh_rate_hz: C.double(viewport.RefreshRateHz),
	}
	C.crane_geometry_update_viewport(g, cv)
}

func craneGeometryGetViewport(g craneGeometryPtr) ViewportMetrics {
	cv := C.crane_geometry_get_viewport(g)
	return ViewportMetrics{
		Width:         float64(cv.width),
		Height:        float64(cv.height),
		ScaleFactor:   float64(cv.scale_factor),
		RefreshRateHz: float64(cv.refresh_rate_hz),
	}
}

func craneGeometryHitTest(g craneGeometryPtr, x, y float64) (NodeID, bool) {
	var out C.crane_node_id
	ok := bool(C.crane_geometry_hit_test(g, C.double(x), C.double(y), &out))
	return NodeID(out), ok
}

func craneGeometryGetLayoutBox(g craneGeometryPtr, nodeID NodeID) (Rect, bool) {
	var out C.crane_rect_t
	ok := bool(C.crane_geometry_get_layout_box(g, C.crane_node_id(nodeID), &out))
	return Rect{
		X:      float64(out.x),
		Y:      float64(out.y),
		Width:  float64(out.width),
		Height: float64(out.height),
	}, ok
}

func craneGeometryIsRendered(g craneGeometryPtr, nodeID NodeID) bool {
	return bool(C.crane_geometry_is_rendered(g, C.crane_node_id(nodeID)))
}

func craneGeometryGetScroll(g craneGeometryPtr, nodeID NodeID) (ScrollMetrics, bool) {
	var out C.crane_scroll_metrics_t
	ok := bool(C.crane_geometry_get_scroll(g, C.crane_node_id(nodeID), &out))
	return ScrollMetrics{
		OffsetX:        float64(out.offset_x),
		OffsetY:        float64(out.offset_y),
		ContentWidth:   float64(out.content_width),
		ContentHeight:  float64(out.content_height),
		ViewportWidth:  float64(out.viewport_width),
		ViewportHeight: float64(out.viewport_height),
	}, ok
}

func craneGeometryGetRenderedText(g craneGeometryPtr, nodeID NodeID) (string, bool) {
	var out C.crane_owned_bytes_t
	ok := bool(C.crane_geometry_get_rendered_text(g, C.crane_node_id(nodeID), &out))
	if !ok {
		C.crane_bytes_free(out)
		return "", false
	}
	return ownedBytesToString(out), true
}

func craneGeometryTrackedCount(g craneGeometryPtr) int {
	return int(C.crane_geometry_tracked_count(g))
}
