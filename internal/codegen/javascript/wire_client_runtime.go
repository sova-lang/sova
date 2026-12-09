package javascript

const sovaWireClientRuntime = `
const WireState = Object.freeze({ Ok: 0, Unauthorized: 1, Forbidden: 2, NotFound: 3, Error: 4 });
const __sovaWireHooks = { beforeCall: [], onUnauthorized: [] };

function __sovaAddBeforeCall(fn) {
  if (typeof fn !== 'function') return () => {};
  __sovaWireHooks.beforeCall.push(fn);
  return () => {
    const i = __sovaWireHooks.beforeCall.indexOf(fn);
    if (i >= 0) __sovaWireHooks.beforeCall.splice(i, 1);
  };
}

function __sovaAddOnUnauthorized(fn) {
  if (typeof fn !== 'function') return () => {};
  __sovaWireHooks.onUnauthorized.push(fn);
  return () => {
    const i = __sovaWireHooks.onUnauthorized.indexOf(fn);
    if (i >= 0) __sovaWireHooks.onUnauthorized.splice(i, 1);
  };
}

if (typeof globalThis !== 'undefined') {
  globalThis.__sovaAddBeforeCall = __sovaAddBeforeCall;
  globalThis.__sovaAddOnUnauthorized = __sovaAddOnUnauthorized;
}

const __sovaWireTraceHeader = 'X-Sova-Wire-Trace';
let __sovaCurrentWireTraceValue = '';

function __sovaNewWireTrace() {
  if (typeof crypto !== 'undefined' && crypto.randomUUID) {
    return crypto.randomUUID();
  }
  const rand = (n) => Math.floor(Math.random() * n).toString(16);
  return rand(0xffffffff).padStart(8, '0') + '-' + rand(0xffff).padStart(4, '0') + '-' + rand(0xffff).padStart(4, '0') + '-' + rand(0xffff).padStart(4, '0') + '-' + rand(0xffffffff).padStart(8, '0') + rand(0xffff).padStart(4, '0');
}

function __sovaCurrentWireTrace() { return __sovaCurrentWireTraceValue; }

if (typeof globalThis !== 'undefined') {
  globalThis.__sovaCurrentWireTrace = __sovaCurrentWireTrace;
}

function __sovaAttachTraceHeader(opts, trace) {
  opts = opts || {};
  const existing = opts.headers;
  if (existing instanceof Headers) {
    existing.set(__sovaWireTraceHeader, trace);
  } else if (Array.isArray(existing)) {
    let seen = false;
    for (const pair of existing) {
      if (Array.isArray(pair) && String(pair[0]).toLowerCase() === __sovaWireTraceHeader.toLowerCase()) {
        pair[1] = trace; seen = true; break;
      }
    }
    if (!seen) existing.push([__sovaWireTraceHeader, trace]);
  } else {
    opts.headers = Object.assign({}, existing || {});
    opts.headers[__sovaWireTraceHeader] = trace;
  }
  return opts;
}

async function __sovaWireCall(ctx) {
  ctx.aborted = false;
  for (const h of __sovaWireHooks.beforeCall) {
    try { await h(ctx); } catch (_) {}
    if (ctx.aborted) break;
  }
  if (ctx.aborted) {
    return { ok: false, status: 401, type: 'basic', headers: new Headers(), json: async () => ({}), text: async () => '', blob: async () => new Blob() };
  }

  const trace = __sovaNewWireTrace();
  ctx.trace = trace;
  ctx.opts = __sovaAttachTraceHeader(ctx.opts, trace);

  const prevTrace = __sovaCurrentWireTraceValue;
  __sovaCurrentWireTraceValue = trace;
  try {
    let res = await fetch(ctx.url, ctx.opts);
    if (res.status === 401 && __sovaWireHooks.onUnauthorized.length > 0) {
      let retry = false;
      for (const h of __sovaWireHooks.onUnauthorized) {
        try {
          if (await h(ctx)) { retry = true; break; }
        } catch (_) {}
      }
      if (retry) {
        res = await fetch(ctx.url, ctx.opts);
      }
    }
    return res;
  } finally {
    __sovaCurrentWireTraceValue = prevTrace;
  }
}
`
