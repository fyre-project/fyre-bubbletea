package fyrebridge

/*
#cgo CFLAGS: -I${SRCDIR}/../../third_party/crane-mock/include
#cgo darwin,arm64 LDFLAGS: ${SRCDIR}/../../third_party/crane-mock/lib/macos-arm64/libcrane_mock.a
#cgo darwin,amd64 LDFLAGS: ${SRCDIR}/../../third_party/crane-mock/lib/macos-x86_64/libcrane_mock.a
#cgo linux,amd64 LDFLAGS: ${SRCDIR}/../../third_party/crane-mock/lib/linux-x86_64/libcrane_mock.a -lm -lpthread
#cgo linux,arm64 LDFLAGS: ${SRCDIR}/../../third_party/crane-mock/lib/linux-aarch64/libcrane_mock.a -lm -lpthread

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
*/
import "C"

import (
	"runtime/cgo"
	"unsafe"
)

// Callback function types stored inside runtime/cgo.Handle.
type (
	cgoEventCallback        func(kind uint32, tabID TabID, payload []byte)
	cgoDynamicRouteCallback func(url, acceptHeader string, parsedProfileWire []byte) string
	cgoSupportsProbeFunc    func(stmt string) bool
	cgoInputHookCallback    func(tabID TabID, inputWire []byte)
	cgoDialogHookCallback   func(requestID uint64, responseWire []byte)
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
) C.crane_owned_bytes_t {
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
func goCraneSupportsProbe(handle C.uintptr_t, stmtPtr *C.uint8_t, stmtLen C.size_t) C.bool {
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
	if handle != 0 {
		cgo.Handle(handle).Delete()
	}
}

//export goCraneOnInput
func goCraneOnInput(handle C.uintptr_t, tabID C.uint64_t, ptr *C.uint8_t, n C.size_t) {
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
	if handle == 0 {
		return
	}
	cb, ok := cgo.Handle(handle).Value().(cgoDialogHookCallback)
	if !ok || cb == nil {
		return
	}
	cb(uint64(requestID), borrowedBytesToGo(ptr, n))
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
		handle = cgo.NewHandle(probe)
		defer handle.Delete()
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
	craneQueryTabTree          uint32 = C.CRANE_QUERY_TAB_TREE
	craneQueryTabHistory       uint32 = C.CRANE_QUERY_TAB_HISTORY
	craneQueryLastAcceptHeader uint32 = C.CRANE_QUERY_LAST_ACCEPT_HEADER
)

func craneHostCreate(mode uint32, dialect string, onEvent cgoEventCallback) (craneHostPtr, cgo.Handle) {
	var handle cgo.Handle
	if onEvent != nil {
		handle = cgo.NewHandle(onEvent)
	}
	dp, dl := stringArg(dialect)
	host := C.fyre_host_create(C.uint32_t(mode), dp, dl, C.uintptr_t(handle))
	if host == nil && handle != 0 {
		handle.Delete()
		return nil, 0
	}
	return host, handle
}

func craneHostStart(host craneHostPtr) bool {
	return C.crane_mock_host_start(host) == C.CRANE_MOCK_OK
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
	h := cgo.NewHandle(hook)
	C.fyre_host_set_input_hook(host, C.uintptr_t(h))
}

func craneHostSetDialogHook(host craneHostPtr, hook cgoDialogHookCallback) {
	if hook == nil {
		C.fyre_host_set_dialog_hook(host, 0)
		return
	}
	h := cgo.NewHandle(hook)
	C.fyre_host_set_dialog_hook(host, C.uintptr_t(h))
}

func craneHostRegisterRoute(host craneHostPtr, path, vml string, offlineCached bool) bool {
	pp, pl := stringArg(path)
	vp, vl := stringArg(vml)
	return C.fyre_host_register_route(host, pp, pl, vp, vl, C.bool(offlineCached)) == C.CRANE_MOCK_OK
}

func craneHostRegisterDynamicRoute(host craneHostPtr, path string, handler cgoDynamicRouteCallback, offlineCached bool) bool {
	pp, pl := stringArg(path)
	h := cgo.NewHandle(handler)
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
	enc := newWireEncoder(256)
	enc.writeOpsList(ops)
	p, l := bytesArg(enc.bytes())
	var out C.crane_owned_bytes_t
	st := C.fyre_host_emit_ops(host, C.crane_tab_id(tabID), p, l, C.bool(false), 0, &out)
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
		handle = cgo.NewHandle(probe)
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
