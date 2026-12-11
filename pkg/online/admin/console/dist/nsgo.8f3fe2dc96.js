// nsgo.js, the loader, runs an app `nsgo build -target web` built, in a
// page of its own or in an element of another page:
//
//   import { mount } from "https://example.com/app/nsgo.0123456789.js";
//   const player = await mount(element, "https://example.com/app/nsgo.json", {
//     params: { user: "Ada" },
//     appearance: "dark",
//     host: { call(name, args) { ... } },
//   });
//   player.hostEvent("message", { text: "Order filled" });
//   player.setAppearance("light");
//
// nsgo.json names the app's files relative to itself. The host answers
// the app's calls: call(name, args) returns the result or a promise of
// it, and a throw or a rejection fails the call with its message; posts
// go to post(name, args) when the host has one, else to call, whose
// answer nobody hears. openURL(url), when the host has it, sees the URLs
// the app opens and returns, or resolves with, whether it took one.
// Without a host option the host is nsgo.json's host module's, whose
// createHost(player) returns it, or a promise of it.
//
// appearance ("light", "dark" or "system"), locale (a BCP 47 tag) and
// fontScale stand in for the system's, as a native host's settings do;
// the player's setAppearance, setLocale and setFontScale change them.
// module, a compiled WebAssembly.Module or a promise of one, spares
// fetching and compiling the wasm, so a page showing the app many times,
// or the wasm compressed, compiles it once.
// onProgress({ loaded, total }) replaces the download bar. total is
// null when the size of the decoded module is unknown. onProgress(null)
// clears the indication when startup ends. The app's host module can
// export onProgress to replace the bar in the app's own page.
//
// The app's own page, nsgo build's index.html, opens on its launch screen, a .nsgo-launch element holding the bar: mount fills the bar and fades the screen out once the app draws its first frame. An onProgress takes the screen away at once, leaving the page's background, so the page draws its own.
//
// A release's nsgo.json names the scripts of the app's realm, which its
// plugins give, such as nsgo-tsx's runtime and bundles: mount loads them into an
// iframe of the page's own before the app starts, so a
// Content-Security-Policy that allows no 'unsafe-eval' runs the app
// (docs/architecture/tool.md#plugins). The iframe is the page's global
// named NSGO_REALM, which the runtime adopts.

let apps = 0;

// Each surface needs its own node IDs and text-measuring context. The
// op numbers and packet layout match internal/platform/web/dom.go.
function newDOM() {
  const els = [], inners = [];
  const decoder = new TextDecoder();
  let ctx = null, font = "", uses = 0;
  return {
    register(id, el, inner) { els[id] = el; inners[id] = inner; },
    forget(id) { els[id] = undefined; inners[id] = undefined; },
    apply(buf, n, bytes) {
      const ops = new Float64Array(buf.buffer, buf.byteOffset, n);
      for (let i = 0; i < n; ) {
        const op = ops[i], id = ops[i + 1];
        i += 2;
        switch (op) {
          case 1: frame(els[id].style, ops, i); i += 5; break;
          case 2: frame(inners[id].style, ops, i); i += 5; break;
          case 3: inners[id].textContent = decoder.decode(bytes.subarray(ops[i], ops[i + 1])); i += 2; break;
          case 4: inners[id].style.whiteSpace = ops[i] ? "pre" : "pre-wrap"; i += 1; break;
        }
      }
    },
    width(f, bytes, n) {
      // A fresh context drops the strings the last one shaped (NSH's
      // MEASURE_ROUNDS).
      if (ctx === null || ++uses >= 5000) {
        uses = 0;
        ctx = typeof OffscreenCanvas !== "undefined" ? new OffscreenCanvas(1, 1).getContext("2d") : document.createElement("canvas").getContext("2d");
        if (font) ctx.font = font;
      }
      if (f !== null && f !== font) { font = f; ctx.font = f; }
      return ctx.measureText(decoder.decode(bytes.subarray(0, n))).width;
    },
  };
}

const px = (v) => Math.round(v * 1000) / 1000 + "px";
function frame(style, ops, i) {
  const mask = ops[i];
  if (mask & 1) style.left = px(ops[i + 1]);
  if (mask & 2) style.top = px(ops[i + 2]);
  if (mask & 4) style.width = px(ops[i + 3]);
  if (mask & 8) style.height = px(ops[i + 4]);
}

// The test host boots its own Wasm binary and uses these same helpers.
// The build appends drawAtlas from the source shared with mini programs.
export const wasmHelpers = { newDOM, drawAtlas };

// mount runs the app nsgo.json at url describes in element, or the whole
// page when element is null; config, when given, is that file's content,
// which spares fetching it, and url (the page's when null) still what its
// names are relative to. It resolves with the player once the app runs.
export async function mount(element, url, options = {}) {
  let launch = element == null ? document.querySelector("body > .nsgo-launch") : null;
  let progress = null;
  try {
    const base = new URL(url ?? ".", document.baseURI);
    const config = options.config ?? (await (await fetch(base)).json());
    const at = (name) => new URL(name, base).href;
    if (typeof globalThis.Go !== "function") await loadScript(at(config.exec));
    const hostModule = options.host === undefined && config.host ? await import(at(config.host)) : null;
    const onProgress = options.onProgress ?? hostModule?.onProgress;
    if (launch && onProgress) {
      launch.remove();
      launch = null;
    }
    progress = options.module ? null : loadProgress(element, onProgress, launch);
    return await runApp(element, at, config, options, hostModule, progress?.report, () => launch && hideLaunch(launch));
  } catch (e) {
    launch?.remove();
    throw e;
  } finally {
    progress?.close();
  }
}

// hideLaunch fades the page's launch screen out over the app's first frame, at once where the reader asks for reduced motion.
function hideLaunch(launch) {
  if (launch.classList.contains("nsgo-launched")) return;
  if (matchMedia("(prefers-reduced-motion: reduce)").matches) {
    launch.remove();
    return;
  }
  let timer = 0;
  const done = () => {
    clearTimeout(timer);
    launch.removeEventListener("transitionend", onEnd);
    launch.remove();
  };
  const onEnd = (e) => {
    if (e.target !== launch || e.propertyName !== "opacity") return;
    done();
  };
  launch.addEventListener("transitionend", onEnd);
  // A page without the screen's transition never ends one.
  timer = setTimeout(done, 1000);
  launch.classList.add("nsgo-launched");
}

async function runApp(element, at, config, options, hostModule, report, shown) {
  const key = `nsgoHost${++apps}`;
  const environment = {
    appearance: options.appearance ?? "system",
    locale: options.locale ?? "",
    fontScale: options.fontScale ?? 0,
  };
  const bridge = {
    params: JSON.stringify(options.params ?? {}),
    environment: JSON.stringify(environment),
    events: [],
  };
  const setting = (name) => (value) => {
    environment[name] = value;
    bridge.environment = JSON.stringify(environment);
    bridge.setEnvironment?.(bridge.environment);
  };
  const player = {
    // hostEvent sends the app an event; a payload that is not JSON
    // throws here.
    hostEvent(name, payload) {
      const data = JSON.stringify(payload ?? null);
      if (data === undefined) throw new TypeError(`the event ${name}'s payload is not JSON`);
      if (bridge.deliver) bridge.deliver(String(name), data);
      else bridge.events.push([String(name), data]);
    },
    // setAppearance shows the app "light" or "dark", or "system" to
    // follow the system again; an appearance the app forces still wins.
    setAppearance: setting("appearance"),
    // setLocale has the app format for a BCP 47 tag, or "" for the
    // browser's language.
    setLocale: setting("locale"),
    // setFontScale sets the text size multiplier, or 0 for the browser's.
    setFontScale: setting("fontScale"),
  };
  let host = options.host;
  if (hostModule && (hostModule.createHost || typeof hostModule.onProgress !== "function")) {
    host = await hostModule.createHost?.(player);
    if (typeof host?.call !== "function") throw new Error("the app's host could not be loaded");
  }
  // An app in an element or with a host has the bridge; one filling the
  // page alone runs with no host.
  const bridged = element != null || host != null;
  if (bridged) globalThis[key] = bridge;
  if (host != null) {
    if (typeof host.call !== "function") throw new TypeError("a host has a call function");
    bridge.call = (id, name, data, post) => {
      const args = JSON.parse(data);
      const fn = post && typeof host.post === "function" ? host.post : host.call;
      const answer = Promise.resolve().then(() => fn.call(host, name, args));
      if (post) {
        answer.catch((e) => console.error(`nsgo: the host's post of ${name}:`, e));
        return;
      }
      answer.then(
        (value) => {
          let text;
          try {
            text = JSON.stringify(value ?? null);
          } catch (e) {
            bridge.reply(id, false, `the host's answer is not JSON: ${e.message}`);
            return;
          }
          bridge.reply(id, true, text);
        },
        (e) => bridge.reply(id, false, String(e?.message ?? e)),
      );
    };
    if (typeof host.openURL === "function") {
      bridge.openURL = (id, url) =>
        Promise.resolve()
          .then(() => host.openURL(url))
          .then(
            (handled) => bridge.opened(id, handled === true),
            () => bridge.opened(id, false),
          );
    }
  }

  const go = new Go();
  // The page's nsgo- parameters are the engine's flags: ?nsgo-fps&nsgo-lang=de.
  for (const [k, v] of new URLSearchParams(location.search)) {
    if (k.startsWith("nsgo-")) go.argv.push(v === "" ? `--${k}` : `--${k}=${v}`);
  }
  go.env = { NSGO_BASE: at(".") };
  if (config.storage) go.env.NSGO_WEB_STORAGE = config.storage;
  if (bridged) go.env.NSGO_HOST = key;
  if (element) {
    element.dataset.nsgoMount = key;
    go.env.NSGO_MOUNT = `[data-nsgo-mount="${key}"]`;
  }
  const timings = { fetchStart: 0, responseEnd: 0, compileEnd: 0, mainStart: 0 };
  const [wasm, realm] = await Promise.all([
    options.module
      ? Promise.resolve(options.module).then(async (module) => {
          const instance = await WebAssembly.instantiate(module, go.importObject);
          timings.compileEnd = markTime("nsgo:wasm-compile-end");
          return { module, instance };
        })
      : instantiateWasm(config, at, go.importObject, report, timings),
    config.scripts?.length && openRealm(config.scripts.map(at), config.realm && at(config.realm)),
  ]);
  // If the build split the module into externalized data chunks, boot chunks or
  // on-demand lazy chunks, apply data chunks and instantiate boot chunks before
  // starting Go, and expose loadChunk/chunkReady on the per-app wasm object.
  let chunkRuntime = null;
  if (config.wasmChunks) {
    chunkRuntime = await initSplitChunks(config.wasmChunks, at, go.importObject, wasm.instance);
  }
  // The realm's scripts load before instantiation, but the global is set
  // after, as the app reads it from its first instruction.
  if (realm) {
    const name = `nsgoRealm${++apps}`;
    globalThis[name] = realm;
    go.env.NSGO_REALM = name;
  }
  timings.mainStart = markTime("nsgo:main-start");
  // The app's loader object holds values the environment cannot carry,
  // as well as config and resource names that can exceed its 8 KiB limit.
  const wasmKey = `nsgoWasm${++apps}`;
  globalThis[wasmKey] = {
    module: wasm.module,
    exec: at(config.exec),
    worker: config.worker ? at(config.worker) : "",
    config: config.release ? JSON.stringify(config) : "",
    resources: config.resources ?? null,
    timings,
    ...wasmHelpers,
    ...(chunkRuntime ?? {}),
    // shown is called once the app's first frame is in the page.
    shown,
  };
  go.env.NSGO_WASM = wasmKey;
  // An app that exits before it draws leaves no launch screen over the page.
  Promise.resolve(go.run(wasm.instance)).finally(shown);
  return player;
}

// loadProgress shows the download in report, or in a bar: the launch screen's, which leaves with the screen, or one of its own in element or the page.
function loadProgress(element, report, launch) {
  if (report) return { report, close: () => report(null) };
  let bar = launch?.querySelector("progress.nsgo-load-progress");
  if (!bar) {
    bar = document.createElement("progress");
    bar.className = "nsgo-load-progress";
    bar.setAttribute("aria-label", "Loading application");
    (launch ?? element ?? document.body).append(bar);
  }
  return {
    close: () => {
      if (!launch) bar.remove();
    },
    report({ loaded, total }) {
      if (total !== null) {
        bar.max = total;
        bar.value = loaded;
      }
    },
  };
}

const wasmHeader = [0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00];

function markTime(name) {
  if (typeof performance === "undefined") return 0;
  try {
    const entry = performance.mark?.(name);
    if (entry && typeof entry.startTime === "number") return entry.startTime;
  } catch {
    // Fall through to performance.now.
  }
  return typeof performance.now === "function" ? performance.now() : 0;
}

function isWasmBytes(bytes) {
  if (bytes.byteLength < wasmHeader.length) return false;
  for (let i = 0; i < wasmHeader.length; i++) {
    if (bytes[i] !== wasmHeader[i]) return false;
  }
  return true;
}

function isGzipBytes(bytes) {
  return bytes.byteLength >= 2 && bytes[0] === 0x1f && bytes[1] === 0x8b;
}

function supportsDecompression(format) {
  if (typeof DecompressionStream !== "function") return false;
  try {
    new DecompressionStream(format);
    return true;
  } catch {
    return false;
  }
}

function wasmCandidates(config, at) {
  const candidates = [];
  if (config.wasmBrotli && supportsDecompression("br")) {
    candidates.push({ url: at(config.wasmBrotli), encoding: "br" });
  }
  if (config.wasmGzip && supportsDecompression("gzip")) {
    candidates.push({ url: at(config.wasmGzip), encoding: "gzip" });
  }
  candidates.push({ url: at(config.wasm), encoding: "" });
  return candidates;
}

// peekStream reads up to minBytes from stream without buffering the rest, and
// returns those bytes beside a stream that replays them followed by the tail.
async function peekStream(stream, minBytes, onEnd) {
  const reader = stream.getReader();
  const chunks = [];
  let len = 0;
  let done = false;
  let ended = false;
  const finish = () => {
    if (!ended) {
      ended = true;
      onEnd?.();
    }
  };
  while (len < minBytes) {
    const res = await reader.read();
    if (res.done) {
      done = true;
      finish();
      break;
    }
    if (res.value && res.value.byteLength > 0) {
      chunks.push(res.value);
      len += res.value.byteLength;
    }
  }
  const head = new Uint8Array(Math.min(len, minBytes));
  let offset = 0;
  for (const chunk of chunks) {
    const take = Math.min(chunk.byteLength, head.byteLength - offset);
    head.set(chunk.subarray(0, take), offset);
    offset += take;
    if (offset >= head.byteLength) break;
  }
  let idx = 0;
  const replayed = new ReadableStream({
    async pull(controller) {
      if (idx < chunks.length) {
        controller.enqueue(chunks[idx++]);
        return;
      }
      if (done) {
        controller.close();
        return;
      }
      const res = await reader.read();
      if (res.done) {
        done = true;
        finish();
        controller.close();
      } else if (res.value) {
        controller.enqueue(res.value);
      }
    },
    cancel(reason) {
      return reader.cancel(reason);
    },
  });
  return { head, stream: replayed };
}

function splitImports(baseImports, primary) {
  const nsgo = { mem: primary.exports.mem, tbl: primary.exports.__nsgo_tbl };
  for (const [k, v] of Object.entries(primary.exports)) {
    if (k.startsWith("__nsgo_")) nsgo[k.slice(7)] = v;
  }
  return Object.assign({}, baseImports, { __nsgo: nsgo });
}

function applyDataBlob(memory, buf) {
  const u8 = buf instanceof Uint8Array ? buf : new Uint8Array(buf);
  const view = new DataView(u8.buffer, u8.byteOffset, u8.byteLength);
  if (view.byteLength < 8 || view.getUint32(0, true) !== 0x4447534e) {
    throw new Error("nsgo: invalid split data chunk");
  }
  const count = view.getUint32(4, true);
  const dst = new Uint8Array(memory.buffer);
  let pos = 8;
  for (let i = 0; i < count; i++) {
    const off = view.getUint32(pos, true);
    const len = view.getUint32(pos + 4, true);
    pos += 8;
    dst.set(u8.subarray(pos, pos + len), off);
    pos += len;
  }
}

async function fetchDataChunk(entry, at) {
  const candidates = [];
  if (entry.brotli && supportsDecompression("br")) candidates.push({ url: at(entry.brotli), encoding: "br" });
  if (entry.gzip && supportsDecompression("gzip")) candidates.push({ url: at(entry.gzip), encoding: "gzip" });
  candidates.push({ url: at(entry.file), encoding: "" });
  for (let i = 0; i < candidates.length; i++) {
    const c = candidates[i];
    try {
      const resp = await fetch(c.url);
      if (!resp.ok) throw new Error(`${c.url} could not be loaded (HTTP ${resp.status})`);
      let bytes = new Uint8Array(await resp.arrayBuffer());
      const isNSGD = bytes.byteLength >= 4 && bytes[0] === 0x4e && bytes[1] === 0x53 && bytes[2] === 0x47 && bytes[3] === 0x44;
      if (c.encoding && !isNSGD) {
        const decoded = new Response(bytes).body.pipeThrough(new DecompressionStream(c.encoding));
        bytes = new Uint8Array(await new Response(decoded).arrayBuffer());
      }
      return bytes;
    } catch (err) {
      if (i === candidates.length - 1) throw err;
    }
  }
}

async function initSplitChunks(chunks, at, baseImports, primary) {
  if (chunks.data?.length) {
    const blobs = await Promise.all(chunks.data.map((d) => fetchDataChunk(d, at)));
    for (const blob of blobs) applyDataBlob(primary.exports.mem, blob);
  }
  const hasSecondary = Boolean(chunks.boot?.length || (chunks.lazy && Object.keys(chunks.lazy).length > 0));
  if (!hasSecondary) return null;
  const secImports = splitImports(baseImports, primary);
  if (chunks.boot?.length) {
    const noopTimings = { fetchStart: 0, responseEnd: 0, compileEnd: 0 };
    await Promise.all(chunks.boot.map((b) => instantiateWasm(b, at, secImports, null, noopTimings)));
  }
  if (!chunks.lazy || Object.keys(chunks.lazy).length === 0) return null;
  const loaded = new Set();
  const inflight = new Map();
  return {
    chunkReady(name) {
      return !chunks.lazy[name] || loaded.has(name);
    },
    loadChunk(name) {
      const entry = chunks.lazy[name];
      if (!entry || loaded.has(name)) return Promise.resolve();
      if (!inflight.has(name)) {
        const noopTimings = { fetchStart: 0, responseEnd: 0, compileEnd: 0 };
        const p = instantiateWasm(entry, at, secImports, null, noopTimings).then(
          () => {
            loaded.add(name);
            inflight.delete(name);
          },
          (err) => {
            inflight.delete(name);
            throw err;
          },
        );
        inflight.set(name, p);
      }
      return inflight.get(name);
    },
  };
}

async function instantiateWasm(config, at, imports, report, timings) {
  const candidates = wasmCandidates(config, at);
  for (let i = 0; i < candidates.length; i++) {
    try {
      return await loadWasmCandidate(candidates[i], config.wasmSize, imports, report, timings);
    } catch (err) {
      if (i === candidates.length - 1) throw err;
    }
  }
}

async function loadWasmCandidate(candidate, size, imports, report, timings) {
  timings.fetchStart = markTime("nsgo:wasm-fetch-start");
  timings.responseEnd = 0;
  timings.compileEnd = 0;
  const response = await fetch(candidate.url);
  if (!response.ok) throw new Error(`${candidate.url} could not be loaded (HTTP ${response.status})`);
  // The stream is decoded by fetch (or by DecompressionStream below). A
  // compressed response's Content-Length counts the encoded bytes, so use the
  // uncompressed module's size from its build.
  const encoding = response.headers.get("Content-Encoding");
  const length = Number(response.headers.get("Content-Length"));
  const validSize = (n) => Number.isSafeInteger(n) && n > 0;
  const total = validSize(size)
    ? size
    : !candidate.encoding && (!encoding || encoding === "identity") && validSize(length)
      ? length
      : null;
  let loaded = 0;
  report?.({ loaded, total });
  const markResponseEnd = () => {
    if (!timings.responseEnd) timings.responseEnd = markTime("nsgo:wasm-response-end");
  };

  let wasmStream = null;
  let decodeInJS = false;
  if (response.body) {
    if (candidate.encoding) {
      const peeked = await peekStream(response.body, wasmHeader.length, markResponseEnd);
      if (isWasmBytes(peeked.head)) {
        // Already decoded by a negotiating host (e.g. Content-Encoding: gzip).
        wasmStream = peeked.stream;
      } else if (candidate.encoding === "gzip" && !isGzipBytes(peeked.head)) {
        await peeked.stream.cancel();
        throw new Error(`${candidate.url} is neither WebAssembly nor gzip`);
      } else {
        decodeInJS = true;
        wasmStream = peeked.stream.pipeThrough(new DecompressionStream(candidate.encoding));
      }
    } else {
      wasmStream = response.body.pipeThrough(new TransformStream({
        flush() { markResponseEnd(); },
      }));
    }
  }

  let result;
  if (wasmStream) {
    const tracked = wasmStream.pipeThrough(new TransformStream({
      transform(chunk, controller) {
        loaded += chunk.byteLength;
        report?.({ loaded, total });
        controller.enqueue(chunk);
      },
      flush() { markResponseEnd(); },
    }));
    const type = response.headers.get("Content-Type")?.split(";")[0].trim().toLowerCase();
    const canStream = typeof WebAssembly.instantiateStreaming === "function" &&
      (decodeInJS || candidate.encoding !== "" || type === "application/wasm");
    if (canStream) {
      result = await WebAssembly.instantiateStreaming(
        new Response(tracked, { headers: { "Content-Type": "application/wasm" } }), imports,
      );
    } else {
      const bytes = await new Response(tracked).arrayBuffer();
      markResponseEnd();
      result = await WebAssembly.instantiate(bytes, imports);
    }
  } else {
    let bytes = await response.arrayBuffer();
    markResponseEnd();
    const view = new Uint8Array(bytes);
    if (candidate.encoding && !isWasmBytes(view)) {
      if (candidate.encoding === "gzip" && !isGzipBytes(view)) {
        throw new Error(`${candidate.url} is neither WebAssembly nor gzip`);
      }
      const decoded = new Response(bytes).body.pipeThrough(new DecompressionStream(candidate.encoding));
      bytes = await new Response(decoded).arrayBuffer();
    }
    loaded = bytes.byteLength;
    report?.({ loaded, total });
    result = await WebAssembly.instantiate(bytes, imports);
  }
  markResponseEnd();
  timings.compileEnd = markTime("nsgo:wasm-compile-end");
  return result;
}

// openRealm makes the hidden iframe an app runs in, and loads into it the
// scripts its realm runs: each is the page's own file, which a policy
// allows where it allows any script.
//
// An offline release names page, an empty document of its own for the frame: a service worker serves the scripts of a frame showing it, and not those of an about:blank frame, which Chrome leaves uncontrolled.
async function openRealm(urls, page) {
  let frame = hiddenFrame();
  if (page) {
    const loaded = new Promise((resolve) => frame.addEventListener("load", resolve, { once: true }));
    frame.src = page;
    document.documentElement.append(frame);
    await loaded;
    // A host that refuses to be framed leaves the frame an error page, so the realm makes do with an about:blank one, as a release without web.offline does.
    if (frame.contentDocument?.URL !== page) {
      frame.remove();
      frame = hiddenFrame();
      page = null;
    }
  }
  if (!page) document.documentElement.append(frame);
  for (const url of urls) await loadScript(url, frame.contentWindow);
  return frame;
}

function hiddenFrame() {
  const frame = document.createElement("iframe");
  frame.setAttribute("aria-hidden", "true");
  frame.setAttribute("tabindex", "-1");
  frame.style.display = "none";
  return frame;
}

const scripts = new Map();

// loadScript runs the classic script at url once in the page's document,
// or in win's: a realm runs each script of its own, as its own realm.
function loadScript(url, win) {
  if (!win && scripts.has(url)) return scripts.get(url);
  const doc = (win ?? globalThis).document;
  const loading = new Promise((resolve, reject) => {
    const script = doc.createElement("script");
    script.src = url;
    script.onload = resolve;
    script.onerror = () => reject(new Error(`${url} could not be loaded`));
    doc.head.append(script);
  });
  if (!win) scripts.set(url, loading);
  return loading;
}

// Shared with the mini-program host. Each sprite occupies eleven little-endian
// float32s followed by one uint32 image index, as packed by
// internal/platform/canvas2d/atlas.go.
function drawAtlas(ctx, img, bytes, density, tints) {
  const sprites = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const alpha = ctx.globalAlpha;
  for (let i = 0; i < bytes.byteLength; i += 48) {
    const sx = sprites.getFloat32(i, true) * density, sy = sprites.getFloat32(i + 4, true) * density;
    const w = sprites.getFloat32(i + 8, true), h = sprites.getFloat32(i + 12, true);
    const a = sprites.getFloat32(i + 16, true), b = sprites.getFloat32(i + 20, true);
    const c = sprites.getFloat32(i + 24, true), d = sprites.getFloat32(i + 28, true);
    const x = sprites.getFloat32(i + 32, true), y = sprites.getFloat32(i + 36, true);
    const spriteAlpha = sprites.getFloat32(i + 40, true);
    const idx = sprites.getUint32(i + 44, true);
    const src = idx === 0 ? img : tints[idx - 1];
    ctx.globalAlpha = alpha * spriteAlpha;
    if (b === 0 && c === 0 && a > 0 && d > 0) {
      ctx.drawImage(src, sx, sy, w * density, h * density, x, y, w * a, h * d);
    } else {
      ctx.save();
      ctx.transform(a, b, c, d, x, y);
      ctx.drawImage(src, sx, sy, w * density, h * density, 0, 0, w, h);
      ctx.restore();
    }
  }
  ctx.globalAlpha = alpha;
}
