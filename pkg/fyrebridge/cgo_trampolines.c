#include "crane_mock.h"
#include <stdint.h>
#include <string.h>

/* Go //export callbacks defined in cgo_bridge.go */
extern void goCraneOnEvent(uintptr_t handle, uint32_t kind, uint64_t tab_id, const uint8_t *ptr, size_t len);
extern crane_owned_bytes_t goCraneDynamicRoute(
    uintptr_t handle,
    const uint8_t *url_ptr, size_t url_len,
    const uint8_t *accept_ptr, size_t accept_len,
    const uint8_t *prof_ptr, size_t prof_len
);
extern bool goCraneSupportsProbe(uintptr_t handle, const uint8_t *stmt_ptr, size_t stmt_len);
extern void goCraneDestroyHandle(uintptr_t handle);
extern void goCraneOnInput(uintptr_t handle, uint64_t tab_id, const uint8_t *ptr, size_t len);
extern void goCraneOnDialog(uintptr_t handle, uint64_t request_id, const uint8_t *ptr, size_t len);
extern crane_owned_bytes_t goCraneInvokeCapability(
    uintptr_t handle,
    const uint8_t *cap_ptr, size_t cap_len,
    const uint8_t *meth_ptr, size_t meth_len,
    const uint8_t *pay_ptr, size_t pay_len
);
extern crane_owned_bytes_t goCraneInvokeNativeFunction(
    uintptr_t handle,
    uint64_t tab_id,
    uint64_t node_id,
    const uint8_t *fn_ptr, size_t fn_len,
    const uint8_t *arg_ptr, size_t arg_len
);

static crane_bytes_t make_bytes(const uint8_t *ptr, size_t len) {
    crane_bytes_t b;
    b.ptr = len > 0 ? ptr : NULL;
    b.len = len;
    return b;
}

static void fyre_on_event_trampoline(void *ctx, uint32_t kind, crane_tab_id tab_id, crane_bytes_t payload) {
    goCraneOnEvent((uintptr_t)ctx, kind, (uint64_t)tab_id, payload.ptr, payload.len);
}

static crane_owned_bytes_t fyre_dynamic_route_trampoline(
    void *ctx,
    crane_bytes_t url,
    crane_bytes_t accept_header,
    crane_bytes_t parsed_profile_wire
) {
    return goCraneDynamicRoute(
        (uintptr_t)ctx,
        url.ptr, url.len,
        accept_header.ptr, accept_header.len,
        parsed_profile_wire.ptr, parsed_profile_wire.len
    );
}

static bool fyre_supports_probe_trampoline(void *ctx, crane_bytes_t stmt) {
    return goCraneSupportsProbe((uintptr_t)ctx, stmt.ptr, stmt.len);
}

static void fyre_destroy_handle_trampoline(void *ctx) {
    goCraneDestroyHandle((uintptr_t)ctx);
}

static void fyre_input_hook_trampoline(void *ctx, crane_tab_id tab_id, crane_bytes_t input_wire) {
    goCraneOnInput((uintptr_t)ctx, (uint64_t)tab_id, input_wire.ptr, input_wire.len);
}

static void fyre_dialog_hook_trampoline(void *ctx, uint64_t request_id, crane_bytes_t resp_wire) {
    goCraneOnDialog((uintptr_t)ctx, request_id, resp_wire.ptr, resp_wire.len);
}

static crane_owned_bytes_t fyre_capability_hook_trampoline(
    void *ctx,
    crane_bytes_t capability_id,
    crane_bytes_t method,
    crane_bytes_t payload_json
) {
    return goCraneInvokeCapability(
        (uintptr_t)ctx,
        capability_id.ptr, capability_id.len,
        method.ptr, method.len,
        payload_json.ptr, payload_json.len
    );
}

static crane_owned_bytes_t fyre_native_function_hook_trampoline(
    void *ctx,
    crane_tab_id tab_id,
    crane_node_id node_id,
    crane_bytes_t function_name,
    crane_bytes_t argument_json
) {
    return goCraneInvokeNativeFunction(
        (uintptr_t)ctx,
        (uint64_t)tab_id,
        (uint64_t)node_id,
        function_name.ptr, function_name.len,
        argument_json.ptr, argument_json.len
    );
}

crane_owned_bytes_t fyre_alloc_and_copy(const uint8_t *src, size_t len) {
    if (src == NULL || len == 0) {
        crane_owned_bytes_t empty = { NULL, 0 };
        return empty;
    }
    crane_owned_bytes_t out = crane_alloc_bytes(len);
    if (out.ptr != NULL && out.len >= len) {
        memcpy(out.ptr, src, len);
    }
    return out;
}

/* ---- Stateless VML, VSS & RFC 9110 Accept Wrappers ---- */

crane_mock_status fyre_vml_parse_ex(
    const uint8_t *vml_ptr, size_t vml_len,
    crane_node_id *io_next_node_id,
    bool extract_envelope,
    crane_owned_bytes_t *out_wire,
    crane_owned_bytes_t *out_err,
    uint32_t *out_err_line,
    uint32_t *out_err_col
) {
    return crane_vml_parse_ex(
        make_bytes(vml_ptr, vml_len),
        io_next_node_id,
        extract_envelope,
        out_wire,
        out_err,
        out_err_line,
        out_err_col
    );
}

crane_mock_status fyre_vml_serialize(
    const uint8_t *wire_ptr, size_t wire_len,
    crane_owned_bytes_t *out_vml
) {
    return crane_vml_serialize(make_bytes(wire_ptr, wire_len), out_vml);
}

crane_mock_status fyre_vss_strip_comments(
    const uint8_t *css_ptr, size_t css_len,
    crane_owned_bytes_t *out_clean
) {
    return crane_vss_strip_comments(make_bytes(css_ptr, css_len), out_clean);
}

crane_mock_status fyre_vss_resolve_url_ex(
    const uint8_t *raw_ptr, size_t raw_len,
    const uint8_t *base_ptr, size_t base_len,
    bool allow_data_scheme,
    crane_owned_bytes_t *out_resolved
) {
    return crane_vss_resolve_url_ex(
        make_bytes(raw_ptr, raw_len),
        make_bytes(base_ptr, base_len),
        allow_data_scheme,
        out_resolved
    );
}

crane_mock_status fyre_vss_parse(
    const uint8_t *css_ptr, size_t css_len,
    const uint8_t *base_ptr, size_t base_len,
    crane_owned_bytes_t *out_wire
) {
    return crane_vss_parse(
        make_bytes(css_ptr, css_len),
        make_bytes(base_ptr, base_len),
        out_wire
    );
}

crane_mock_status fyre_vss_parse_inline_style(
    const uint8_t *style_ptr, size_t style_len,
    crane_owned_bytes_t *out_wire
) {
    return crane_vss_parse_inline_style(make_bytes(style_ptr, style_len), out_wire);
}

crane_mock_status fyre_vss_resolve(
    const uint8_t *req_ptr, size_t req_len,
    bool has_probe,
    uintptr_t probe_handle,
    crane_owned_bytes_t *out_wire
) {
    return crane_vss_resolve(
        make_bytes(req_ptr, req_len),
        has_probe ? fyre_supports_probe_trampoline : NULL,
        has_probe ? (void *)probe_handle : NULL,
        out_wire
    );
}

crane_mock_status fyre_accept_parse_detailed(
    const uint8_t *hdr_ptr, size_t hdr_len,
    const uint8_t *filter_ptr, size_t filter_len,
    crane_owned_bytes_t *out_profile_wire,
    double *out_quality
) {
    return crane_accept_parse_detailed(
        make_bytes(hdr_ptr, hdr_len),
        make_bytes(filter_ptr, filter_len),
        out_profile_wire,
        out_quality
    );
}

crane_mock_status fyre_accept_format(
    const uint8_t *prof_ptr, size_t prof_len,
    crane_owned_bytes_t *out_header
) {
    return crane_accept_format(make_bytes(prof_ptr, prof_len), out_header);
}

/* ---- Stateful Mock Host Wrappers ---- */

crane_mock_host_t *fyre_host_create(
    uint32_t mode,
    const uint8_t *dialect_ptr, size_t dialect_len,
    uintptr_t event_handle
) {
    crane_mock_host_options_t opts;
    opts.struct_size = (uint32_t)sizeof(crane_mock_host_options_t);
    opts.mode = mode;
    opts.dialect = make_bytes(dialect_ptr, dialect_len);
    opts.on_event = event_handle != 0 ? fyre_on_event_trampoline : NULL;
    opts.event_ctx = (void *)event_handle;
    return crane_mock_host_create(&opts);
}

void fyre_host_clear_delegate(crane_mock_host_t *host) {
    crane_mock_host_set_delegate(host, NULL, NULL);
}

void fyre_host_set_input_hook(crane_mock_host_t *host, uintptr_t hook_handle) {
    if (hook_handle != 0) {
        crane_mock_host_set_input_hook(host, fyre_input_hook_trampoline, (void *)hook_handle, fyre_destroy_handle_trampoline);
    } else {
        crane_mock_host_set_input_hook(host, NULL, NULL, NULL);
    }
}

void fyre_host_set_dialog_hook(crane_mock_host_t *host, uintptr_t hook_handle) {
    if (hook_handle != 0) {
        crane_mock_host_set_dialog_hook(host, fyre_dialog_hook_trampoline, (void *)hook_handle, fyre_destroy_handle_trampoline);
    } else {
        crane_mock_host_set_dialog_hook(host, NULL, NULL, NULL);
    }
}

crane_mock_status fyre_host_register_route(
    crane_mock_host_t *host,
    const uint8_t *path_ptr, size_t path_len,
    const uint8_t *vml_ptr, size_t vml_len,
    bool offline_cached
) {
    return crane_mock_host_register_route(
        host,
        make_bytes(path_ptr, path_len),
        make_bytes(vml_ptr, vml_len),
        offline_cached
    );
}

crane_mock_status fyre_host_register_dynamic_route(
    crane_mock_host_t *host,
    const uint8_t *path_ptr, size_t path_len,
    uintptr_t handler_handle,
    bool offline_cached
) {
    return crane_mock_host_register_dynamic_route(
        host,
        make_bytes(path_ptr, path_len),
        fyre_dynamic_route_trampoline,
        (void *)handler_handle,
        fyre_destroy_handle_trampoline,
        offline_cached
    );
}

crane_mock_status fyre_host_register_failing_route(
    crane_mock_host_t *host,
    const uint8_t *path_ptr, size_t path_len,
    bool has_status_code,
    int32_t status_code,
    const uint8_t *msg_ptr, size_t msg_len,
    bool is_offline
) {
    return crane_mock_host_register_failing_route(
        host,
        make_bytes(path_ptr, path_len),
        has_status_code,
        status_code,
        make_bytes(msg_ptr, msg_len),
        is_offline
    );
}

crane_mock_status fyre_host_register_stylesheet(
    crane_mock_host_t *host,
    const uint8_t *path_ptr, size_t path_len,
    const uint8_t *ct_ptr, size_t ct_len,
    const uint8_t *body_ptr, size_t body_len,
    bool offline_cached
) {
    return crane_mock_host_register_stylesheet(
        host,
        make_bytes(path_ptr, path_len),
        make_bytes(ct_ptr, ct_len),
        make_bytes(body_ptr, body_len),
        offline_cached
    );
}

crane_mock_status fyre_host_register_failing_stylesheet(
    crane_mock_host_t *host,
    const uint8_t *path_ptr, size_t path_len,
    int32_t status_code,
    const uint8_t *msg_ptr, size_t msg_len
) {
    return crane_mock_host_register_failing_stylesheet(
        host,
        make_bytes(path_ptr, path_len),
        status_code,
        make_bytes(msg_ptr, msg_len)
    );
}

void fyre_host_unregister_stylesheet(
    crane_mock_host_t *host,
    const uint8_t *path_ptr, size_t path_len
) {
    crane_mock_host_unregister_stylesheet(host, make_bytes(path_ptr, path_len));
}

crane_mock_status fyre_host_create_tab(
    crane_mock_host_t *host,
    const uint8_t *url_ptr, size_t url_len,
    crane_tab_id *out_tab_id
) {
    return crane_mock_host_create_tab(host, make_bytes(url_ptr, url_len), out_tab_id);
}

void fyre_host_navigate(
    crane_mock_host_t *host,
    crane_tab_id tab_id,
    const uint8_t *url_ptr, size_t url_len
) {
    crane_mock_host_navigate(host, tab_id, make_bytes(url_ptr, url_len));
}

void fyre_host_dispatch_input(
    crane_mock_host_t *host,
    crane_tab_id tab_id,
    const uint8_t *wire_ptr, size_t wire_len
) {
    crane_mock_host_dispatch_input(host, tab_id, make_bytes(wire_ptr, wire_len));
}

void fyre_host_respond_dialog(
    crane_mock_host_t *host,
    uint64_t request_id,
    const uint8_t *wire_ptr, size_t wire_len
) {
    crane_mock_host_respond_dialog(host, request_id, make_bytes(wire_ptr, wire_len));
}

crane_mock_status fyre_host_load_vml_ex(
    crane_mock_host_t *host,
    crane_tab_id tab_id,
    const uint8_t *url_ptr, size_t url_len,
    const uint8_t *vml_ptr, size_t vml_len,
    uint8_t presentation_hint,
    crane_owned_bytes_t *out_commit_wire
) {
    return crane_mock_host_load_vml_ex(
        host,
        tab_id,
        make_bytes(url_ptr, url_len),
        make_bytes(vml_ptr, vml_len),
        presentation_hint,
        out_commit_wire
    );
}

crane_mock_status fyre_host_emit_ops(
    crane_mock_host_t *host,
    crane_tab_id tab_id,
    const uint8_t *ops_ptr, size_t ops_len,
    bool has_explicit_sequence,
    uint64_t explicit_sequence,
    crane_owned_bytes_t *out_commit_wire
) {
    return crane_mock_host_emit_ops(
        host,
        tab_id,
        make_bytes(ops_ptr, ops_len),
        has_explicit_sequence,
        explicit_sequence,
        out_commit_wire
    );
}

void fyre_host_emit_dialog(
    crane_mock_host_t *host,
    const uint8_t *dlg_ptr, size_t dlg_len
) {
    crane_mock_host_emit_dialog(host, make_bytes(dlg_ptr, dlg_len));
}

void fyre_host_set_client_profile(
    crane_mock_host_t *host,
    const uint8_t *prof_ptr, size_t prof_len
) {
    crane_mock_host_set_client_profile(host, make_bytes(prof_ptr, prof_len));
}

void fyre_host_set_dialect_capabilities(
    crane_mock_host_t *host,
    const uint8_t *caps_ptr, size_t caps_len,
    bool has_probe,
    uintptr_t probe_handle
) {
    crane_mock_host_set_dialect_capabilities(
        host,
        make_bytes(caps_ptr, caps_len),
        has_probe ? fyre_supports_probe_trampoline : NULL,
        has_probe ? (void *)probe_handle : NULL,
        has_probe ? fyre_destroy_handle_trampoline : NULL
    );
}

crane_mock_status fyre_wire_to_json(
    uint32_t kind,
    const uint8_t *wire_ptr, size_t wire_len,
    crane_owned_bytes_t *out_json
) {
    return crane_wire_to_json(kind, make_bytes(wire_ptr, wire_len), out_json);
}

/* ---- v0.2.0 Dialect Manifest, Capabilities, Native Functions & DevTools ---- */

crane_mock_status fyre_host_register_dialect_manifest(
    crane_mock_host_t *host,
    const uint8_t *manifest_ptr, size_t manifest_len
) {
    return crane_mock_host_register_dialect_manifest(host, make_bytes(manifest_ptr, manifest_len));
}

void fyre_host_set_capability_hook(crane_mock_host_t *host, uintptr_t hook_handle) {
    if (hook_handle != 0) {
        crane_mock_host_set_capability_hook(
            host,
            fyre_capability_hook_trampoline,
            (void *)hook_handle,
            fyre_destroy_handle_trampoline
        );
    } else {
        crane_mock_host_set_capability_hook(host, NULL, NULL, NULL);
    }
}

crane_mock_status fyre_host_invoke_capability(
    crane_mock_host_t *host,
    const uint8_t *cap_ptr, size_t cap_len,
    const uint8_t *meth_ptr, size_t meth_len,
    const uint8_t *pay_ptr, size_t pay_len,
    crane_owned_bytes_t *out_result_json
) {
    return crane_mock_host_invoke_capability(
        host,
        make_bytes(cap_ptr, cap_len),
        make_bytes(meth_ptr, meth_len),
        make_bytes(pay_ptr, pay_len),
        out_result_json
    );
}

void fyre_host_set_native_function_hook(crane_mock_host_t *host, uintptr_t hook_handle) {
    if (hook_handle != 0) {
        crane_mock_host_set_native_function_hook(
            host,
            fyre_native_function_hook_trampoline,
            (void *)hook_handle,
            fyre_destroy_handle_trampoline
        );
    } else {
        crane_mock_host_set_native_function_hook(host, NULL, NULL, NULL);
    }
}

crane_mock_status fyre_host_invoke_native_function(
    crane_mock_host_t *host,
    crane_tab_id tab_id,
    crane_node_id node_id,
    const uint8_t *fn_ptr, size_t fn_len,
    const uint8_t *arg_ptr, size_t arg_len,
    crane_owned_bytes_t *out_result_json
) {
    return crane_mock_host_invoke_native_function(
        host,
        tab_id,
        node_id,
        make_bytes(fn_ptr, fn_len),
        make_bytes(arg_ptr, arg_len),
        out_result_json
    );
}

crane_mock_status fyre_host_start_devtools(
    crane_mock_host_t *host,
    const uint8_t *opts_ptr, size_t opts_len,
    crane_owned_bytes_t *out_info_wire
) {
    return crane_mock_host_start_devtools(host, make_bytes(opts_ptr, opts_len), out_info_wire);
}

void fyre_host_register_capability_id(
    crane_mock_host_t *host,
    const uint8_t *id_ptr, size_t id_len
) {
    crane_mock_host_register_capability_id(host, make_bytes(id_ptr, id_len));
}

void fyre_host_unregister_capability_id(
    crane_mock_host_t *host,
    const uint8_t *id_ptr, size_t id_len
) {
    crane_mock_host_unregister_capability_id(host, make_bytes(id_ptr, id_len));
}

void fyre_host_set_network_reachability(
    crane_mock_host_t *host,
    const uint8_t *wire_ptr, size_t wire_len
) {
    crane_mock_host_set_network_reachability(host, make_bytes(wire_ptr, wire_len));
}

void fyre_host_set_preferences(
    crane_mock_host_t *host,
    const uint8_t *wire_ptr, size_t wire_len
) {
    crane_mock_host_set_preferences(host, make_bytes(wire_ptr, wire_len));
}

void fyre_host_emit_console(
    crane_mock_host_t *host,
    uint8_t level,
    const uint8_t *msg_ptr, size_t msg_len
) {
    crane_mock_host_emit_console(host, level, make_bytes(msg_ptr, msg_len));
}

void fyre_host_emit_navigation(
    crane_mock_host_t *host,
    const uint8_t *nav_ptr, size_t nav_len
) {
    crane_mock_host_emit_navigation(host, make_bytes(nav_ptr, nav_len));
}

void fyre_host_emit_font_face(
    crane_mock_host_t *host,
    const uint8_t *ff_ptr, size_t ff_len
) {
    crane_mock_host_emit_font_face(host, make_bytes(ff_ptr, ff_len));
}

void fyre_host_set_css_env(
    crane_mock_host_t *host,
    crane_tab_id tab_id,
    const uint8_t *env_ptr, size_t env_len
) {
    crane_mock_host_set_css_env(host, tab_id, make_bytes(env_ptr, env_len));
}

/* ---- GeometrySnapshot C ABI Wrapper ---- */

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
) {
    crane_geometry_update_node(
        g,
        node_id,
        frame,
        is_rendered,
        z_order,
        has_scroll,
        scroll,
        has_rendered_text,
        make_bytes(txt_ptr, txt_len)
    );
}
