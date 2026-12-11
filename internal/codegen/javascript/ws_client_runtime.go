package javascript

const sovaWSClientRuntime = `
var __sova_ws = null;
var __sova_ws_wires = {};
var __sova_ws_wire_param_descs = {};
var __sova_ws_var_listeners = {};
var __sova_ws_pending = {};
var __sova_ws_reconnect_ms = 1000;
var __sova_ws_call_seq = 0;
var __sova_ws_is_open = false;
var __sova_ws_open_count = 0;
var __sova_ws_socket_listeners = { open: [], close: [] };
function __sovaOnSocket(kind, fn) {
  var list = __sova_ws_socket_listeners[kind];
  if (!list || typeof fn !== 'function') { return function () { return null; }; }
  list.push(fn);
  return function () {
    var idx = list.indexOf(fn);
    if (idx >= 0) { list.splice(idx, 1); }
    return null;
  };
}
function __sovaSocketConnected() { return __sova_ws_is_open; }
function __sovaFireSocket(kind, arg) {
  var list = __sova_ws_socket_listeners[kind].slice();
  for (var i = 0; i < list.length; i++) {
    try { list[i](arg); } catch (_) {}
  }
}
function __sovaRegisterWire(name, fn, paramDescs) {
  __sova_ws_wires[name] = fn;
  if (paramDescs) { __sova_ws_wire_param_descs[name] = paramDescs; }
}
function __sovaOnWireVar(name, fn) {
  (__sova_ws_var_listeners[name] = __sova_ws_var_listeners[name] || []).push(fn);
}
function __sovaMakeReactiveWireCell(name) {
  return {
    _value: null,
    __obsValue: [],
    __sova_wire_name: name,
    get value() {
      var t = globalThis.__sovaReactiveRead;
      if (t) { t(this, 'value'); }
      return this._value;
    },
    set value(v) {
      var __old = this._value;
      if (__old === v) { return; }
      this._value = v;
      var __obs = this.__obsValue;
      for (var __i = 0; __i < __obs.length; __i++) {
        try { __obs[__i](__old, v); } catch (_) {}
      }
    },
    observeValue: function (fn) {
      var __cell = this;
      var __active = true;
      __cell.__obsValue = __cell.__obsValue.concat([fn]);
      return function () {
        if (!__active) { return null; }
        __active = false;
        var __at = __cell.__obsValue.indexOf(fn);
        if (__at < 0) { return null; }
        var __next = __cell.__obsValue.slice();
        __next.splice(__at, 1);
        __cell.__obsValue = __next;
        return null;
      };
    },
  };
}
function __sovaWSCall(name, args) {
  return new Promise(function (resolve) {
    if (!__sova_ws || __sova_ws.readyState !== 1) {
      resolve({ value: null, state: 4 });
      return;
    }
    __sova_ws_call_seq += 1;
    var id = 'c' + __sova_ws_call_seq;
    __sova_ws_pending[id] = resolve;
    __sova_ws.send(JSON.stringify({ op: 'call', id: id, fn: name, args: (args || []) }));
  });
}
async function __sovaWSDispatch(env) {
  if (!env) return;
  if (env.op === 'reply') {
    var pending = __sova_ws_pending[env.id];
    if (pending) {
      delete __sova_ws_pending[env.id];
      var value = env.value;
      if (typeof value === 'string') { try { value = JSON.parse(value); } catch (_) {} }
      var state = 0;
      if (value && typeof value === 'object' && 'value' in value && 'state' in value) {
        state = value.state || 0;
        value = value.value;
      }
      pending({ value: value, state: state });
      return;
    }
    __sovaWSDeliverReplyInbound(env);
    return;
  }
  if (env.op === 'call') {
    var fn = __sova_ws_wires[env.fn];
    if (!fn) return;
    var args = [];
    try { args = env.args ? JSON.parse(typeof env.args === 'string' ? env.args : JSON.stringify(env.args)) : []; }
    catch (e) { args = []; }
    if (!Array.isArray(args)) args = [];
    var descs = __sova_ws_wire_param_descs[env.fn];
    if (descs && typeof __sovaReify === 'function') {
      for (var __ai = 0; __ai < args.length; __ai++) {
        if (descs[__ai]) { args[__ai] = __sovaReify(args[__ai], descs[__ai]); }
      }
    }
    try {
      var result = await fn.apply(null, args);
      if (env.id && __sova_ws && __sova_ws.readyState === 1) {
        __sova_ws.send(JSON.stringify({ op: 'reply', id: env.id, value: result === undefined ? null : result }));
      }
    } catch (err) {
      if (env.id && __sova_ws && __sova_ws.readyState === 1) {
        __sova_ws.send(JSON.stringify({ op: 'reply', id: env.id, error: String(err) }));
      }
    }
    return;
  }
  if (env.op === 'var') {
    var listeners = __sova_ws_var_listeners[env.fn] || [];
    var value = env.value;
    if (typeof value === 'string') { try { value = JSON.parse(value); } catch (_) {} }
    for (var i = 0; i < listeners.length; i++) {
      try { listeners[i](value); } catch (_) {}
    }
  }
}
function __sovaWSDeliverReplyInbound(env) { /* placeholder for backend-side server-push reply path */ }
function __sovaConnectWS() {
  if (typeof window === 'undefined' || typeof WebSocket === 'undefined') return;
  try {
    var proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    var host = window.location.host;
    var url = (typeof window !== 'undefined' && window.__sovaWSOverrideURL) ? window.__sovaWSOverrideURL : (proto + '//' + host + '/__sova/ws');
    var sock = new WebSocket(url);
    __sova_ws = sock;
    var opened = false;
    sock.onopen = function () {
      __sova_ws_reconnect_ms = 1000;
      opened = true;
      __sova_ws_is_open = true;
      __sova_ws_open_count += 1;
      __sovaFireSocket('open', __sova_ws_open_count > 1);
    };
    sock.onmessage = function (ev) {
      var env;
      try { env = JSON.parse(ev.data); } catch (_) { return; }
      __sovaWSDispatch(env);
    };
    sock.onclose = function () {
      __sova_ws = null;
      if (opened) {
        opened = false;
        __sova_ws_is_open = false;
        __sovaFireSocket('close');
      }
      setTimeout(__sovaConnectWS, __sova_ws_reconnect_ms);
      __sova_ws_reconnect_ms = Math.min(__sova_ws_reconnect_ms * 2, 30000);
    };
    sock.onerror = function () { try { sock.close(); } catch (_) {} };
  } catch (e) {
    setTimeout(__sovaConnectWS, __sova_ws_reconnect_ms);
    __sova_ws_reconnect_ms = Math.min(__sova_ws_reconnect_ms * 2, 30000);
  }
}
if (typeof window !== 'undefined') {
  if (document.readyState === 'complete' || document.readyState === 'interactive') {
    __sovaConnectWS();
  } else {
    window.addEventListener('DOMContentLoaded', __sovaConnectWS);
  }
}
`
