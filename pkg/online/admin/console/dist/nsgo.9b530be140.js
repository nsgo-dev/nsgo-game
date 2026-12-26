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
//   player.unmount();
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
// onExit(code) hears the app's Go program exit, 0 when main returns, and onPanic({ message, stack, code }) hears it end in a panic or a fatal error first: message is the runtime's `panic:` or `fatal error:` line and stack the goroutine trace after it. A program that exits with a code other than 0 after such a line calls onPanic, then onExit; neither is called after unmount. The host module can export either, which the mount options override, as onProgress. Without them the trace reaches only the console.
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
  let ctx = null, font = "", lang = "", uses = 0;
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
    // f and l are the font and the language ("" for the page's own), null when unchanged since the last call.
    width(f, l, bytes, n) {
      // A fresh context drops the strings the last one shaped (NSH's
      // MEASURE_ROUNDS).
      if (ctx === null || ++uses >= 5000) {
        uses = 0;
        ctx = typeof OffscreenCanvas !== "undefined" ? new OffscreenCanvas(1, 1).getContext("2d") : document.createElement("canvas").getContext("2d");
        if (lang && "lang" in ctx) ctx.lang = lang;
        if (font) ctx.font = font;
      }
      // Only a context's own lang gives an OffscreenCanvas a language: it has no element whose lang attribute fonts follow.
      if (l !== null && l !== lang) { lang = l; if ("lang" in ctx) ctx.lang = l || "inherit"; }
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

// ChunkVersionMismatchError reports that a lazy WebAssembly chunk could not be
// loaded because the running page is older than the deployed release.
export class ChunkVersionMismatchError extends Error {
  constructor(chunk, message, options = {}) {
    super(message, options.cause !== undefined ? { cause: options.cause } : undefined);
    this.name = "ChunkVersionMismatchError";
    this.chunk = chunk;
    if (options.expected) this.expected = options.expected;
    if (options.latest) this.latest = options.latest;
    if (options.status) this.status = options.status;
  }
}

// mount runs the app nsgo.json at url describes in element, or the whole
// page when element is null; config, when given, is that file's content,
// which spares fetching it, and url (the page's when null) still what its
// names are relative to. It resolves with the player once the app runs.
export async function mount(element, url, options = {}) {
  let launch = element == null ? document.querySelector("body > .nsgo-launch") : null;
  let progress = null;
  let cancelLaunch = null;
  const shown = () => {
    if (!launch || launch.classList?.contains("nsgo-launch-failed")) return;
    cancelLaunch = hideLaunch(launch);
  };
  const stopLaunch = () => {
    if (cancelLaunch) {
      cancelLaunch();
      cancelLaunch = null;
    } else {
      launch?.remove();
    }
    launch = null;
  };
  try {
    const base = new URL(url ?? ".", document.baseURI);
    const config = options.config ?? (await (await fetch(base)).json());
    const at = (name) => new URL(name, base).href;
    const descriptorURL = url != null ? base.href : at("nsgo.json");
    if (typeof globalThis.Go !== "function") await loadScript(at(config.exec));
    const hostModule = options.host === undefined && config.host ? await import(at(config.host)) : null;
    const onProgress = options.onProgress ?? hostModule?.onProgress;
    if (launch && onProgress) {
      launch.remove();
      launch = null;
    }
    progress = options.module ? null : loadProgress(element, onProgress, launch);
    return await runApp(element, at, config, descriptorURL, options, hostModule, progress, shown, stopLaunch);
  } catch (e) {
    stopLaunch();
    throw e;
  } finally {
    progress?.close();
  }
}

// hideLaunch fades the page's launch screen out over the app's first frame, at once where the reader asks for reduced motion.
function hideLaunch(launch) {
  if (launch.classList.contains("nsgo-launched")) return null;
  if (matchMedia("(prefers-reduced-motion: reduce)").matches) {
    launch.remove();
    return null;
  }
  let timer = 0;
  let finished = false;
  const done = () => {
    if (finished) return;
    finished = true;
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
  return done;
}

async function runApp(element, at, config, descriptorURL, options, hostModule, progress, shown, stopLaunch) {
  const report = progress?.report;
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
  let unmounted = false;
  let bridged = false;
  let mounted = false;
  let realm = null;
  let realmKey = "";
  let wasmKey = "";
  let wasmObj = null;
  const unmount = () => {
    if (unmounted) return;
    unmounted = true;
    stopLaunch?.();
    const stop = bridge.unmount ?? wasmObj?.unmount;
    bridge.unmount = null;
    bridge.unmounted = true;
    if (wasmObj) {
      wasmObj.unmounted = true;
      wasmObj.unmount = null;
      wasmObj.shown = null;
    }
    if (Array.isArray(bridge.events)) bridge.events.length = 0;
    bridge.events = null;
    bridge.deliver = null;
    bridge.setEnvironment = null;
    bridge.reply = null;
    bridge.opened = null;
    bridge.call = null;
    bridge.openURL = null;
    if (typeof stop === "function") {
      try {
        stop();
      } catch {
        // Surface teardown must still release loader globals and DOM handles.
      }
    }
    if (bridged && globalThis[key] === bridge) delete globalThis[key];
    if (wasmKey && globalThis[wasmKey] === wasmObj) delete globalThis[wasmKey];
    if (realmKey && globalThis[realmKey] === realm) delete globalThis[realmKey];
    if (realm) {
      realm.remove();
      realm = null;
    }
    if (element && mounted && element.dataset?.nsgoMount === key) {
      delete element.dataset.nsgoMount;
    }
  };
  const setting = (name) => (value) => {
    if (unmounted) return;
    environment[name] = value;
    bridge.environment = JSON.stringify(environment);
    bridge.setEnvironment?.(bridge.environment);
  };
  const player = {
    // hostEvent sends the app an event; a payload that is not JSON
    // throws here.
    hostEvent(name, payload) {
      if (unmounted) return;
      const data = JSON.stringify(payload ?? null);
      if (data === undefined) throw new TypeError(`the event ${name}'s payload is not JSON`);
      if (bridge.deliver) bridge.deliver(String(name), data);
      else if (Array.isArray(bridge.events)) bridge.events.push([String(name), data]);
    },
    // setAppearance shows the app "light" or "dark", or "system" to
    // follow the system again; an appearance the app forces still wins.
    setAppearance: setting("appearance"),
    // setLocale has the app format for a BCP 47 tag, or "" for the
    // browser's language.
    setLocale: setting("locale"),
    // setFontScale sets the text size multiplier, or 0 for the browser's.
    setFontScale: setting("fontScale"),
    // unmount stops the app, releases its DOM listeners and observers,
    // removes its realm iframe and deletes its loader globals.
    unmount,
  };
  try {
    let host = options.host;
    // A host module may give callbacks alone, without a host.
    const hooksOnly = hostModule && ["onProgress", "onExit", "onPanic"].some((name) => typeof hostModule[name] === "function");
    if (hostModule && (hostModule.createHost || !hooksOnly)) {
      host = await hostModule.createHost?.(player);
      if (unmounted) return player;
      if (typeof host?.call !== "function") throw new Error("the app's host could not be loaded");
    }
    if (unmounted) return player;
    // An app in an element or with a host has the bridge; one filling the
    // page alone runs with no host.
    bridged = element != null || host != null;
    if (bridged) globalThis[key] = bridge;
    if (host != null) {
      if (typeof host.call !== "function") throw new TypeError("a host has a call function");
      bridge.call = (id, name, data, post) => {
        if (unmounted) return;
        const args = JSON.parse(data);
        const fn = post && typeof host.post === "function" ? host.post : host.call;
        const answer = Promise.resolve().then(() => fn.call(host, name, args));
        if (post) {
          answer.catch((e) => console.error(`nsgo: the host's post of ${name}:`, e));
          return;
        }
        answer.then(
          (value) => {
            if (unmounted) return;
            let text;
            try {
              text = JSON.stringify(value ?? null);
            } catch (e) {
              bridge.reply?.(id, false, `the host's answer is not JSON: ${e.message}`);
              return;
            }
            bridge.reply?.(id, true, text);
          },
          (e) => {
            if (!unmounted) bridge.reply?.(id, false, String(e?.message ?? e));
          },
        );
      };
      if (typeof host.openURL === "function") {
        bridge.openURL = (id, url) => {
          if (unmounted) return;
          return Promise.resolve()
            .then(() => host.openURL(url))
            .then(
              (handled) => {
                if (!unmounted) bridge.opened?.(id, handled === true);
              },
              () => {
                if (!unmounted) bridge.opened?.(id, false);
              },
            );
        };
      }
    }

    const go = new Go();
    const onExit = options.onExit ?? hostModule?.onExit;
    const onPanic = options.onPanic ?? hostModule?.onPanic;
    const exit = typeof onExit === "function" || typeof onPanic === "function" ? watchExit(go, typeof onPanic === "function") : null;
    // The page's nsgo- parameters are the engine's flags: ?nsgo-fps&nsgo-lang=de.
    for (const [k, v] of new URLSearchParams(location.search)) {
      if (k.startsWith("nsgo-")) go.argv.push(v === "" ? `--${k}` : `--${k}=${v}`);
    }
    go.env = { NSGO_BASE: at(".") };
    if (config.storage) go.env.NSGO_WEB_STORAGE = config.storage;
    if (bridged) go.env.NSGO_HOST = key;
    if (element) {
      if (!element.dataset) element.dataset = {};
      element.dataset.nsgoMount = key;
      mounted = true;
      go.env.NSGO_MOUNT = `[data-nsgo-mount="${key}"]`;
    }
    const primaryImports = config.wasmChunks ? primarySplitImports(go.importObject, config.wasmChunks) : go.importObject;
    const timings = { fetchStart: 0, responseEnd: 0, compileEnd: 0, mainStart: 0 };
    const realmPromise = config.scripts?.length
      ? openRealm(config.scripts.map(at), config.realm && at(config.realm), () => unmounted).then((frame) => {
          if (!frame) return null;
          if (unmounted) {
            frame.remove();
            return null;
          }
          realm = frame;
          return frame;
        })
      : null;
    if (realmPromise) realmPromise.catch(() => {});
    const [wasm] = await Promise.all([
      options.module
        ? Promise.resolve(options.module).then(async (module) => {
            const instance = await WebAssembly.instantiate(module, primaryImports);
            timings.compileEnd = markTime("nsgo:wasm-compile-end");
            return { module, instance };
          })
        : instantiateWasm(config, at, primaryImports, report, timings),
      realmPromise,
    ]);
    if (unmounted) return player;
    // Keep the launch screen's progress bar animating indeterminately while
    // split chunks load and Go initializes until the first frame draws.
    progress?.wait?.();
    // If the build split the module into externalized data chunks, boot chunks or
    // on-demand lazy chunks, apply data chunks and instantiate boot chunks before
    // starting Go, and expose loadChunk/chunkReady on the per-app wasm object.
    let chunkRuntime = null;
    if (config.wasmChunks) {
      chunkRuntime = await initSplitChunks(config, at, descriptorURL, go.importObject, wasm.instance, options);
    }
    if (unmounted) return player;
    // The realm's scripts load before instantiation, but the global is set
    // after, as the app reads it from its first instruction.
    if (realm) {
      realmKey = `nsgoRealm${++apps}`;
      globalThis[realmKey] = realm;
      go.env.NSGO_REALM = realmKey;
    }
    timings.mainStart = markTime("nsgo:main-start");
    // The app's loader object holds values the environment cannot carry,
    // as well as config and resource names that can exceed its 8 KiB limit.
    wasmKey = `nsgoWasm${++apps}`;
    wasmObj = {
      module: wasm.module,
      exec: at(config.exec),
      worker: config.worker ? at(config.worker) : "",
      config: config.release ? JSON.stringify(config) : "",
      resources: config.resources ?? null,
      timings,
      ...wasmHelpers,
      ...(chunkRuntime ?? {}),
      // shown is called once the app's first frame is in the page.
      shown: () => {
        if (!unmounted) shown();
      },
    };
    globalThis[wasmKey] = wasmObj;
    go.env.NSGO_WASM = wasmKey;
    // Report panic/exit before hiding the launch screen so an error screen
    // marked with .nsgo-launch-failed stays visible. An app that exits
    // normally before drawing still leaves no launch screen over the page.
    Promise.resolve(go.run(wasm.instance)).finally(() => {
      if (unmounted) return;
      exit?.report(onPanic, onExit);
      shown();
    });
    return player;
  } catch (e) {
    unmount();
    throw e;
  }
}

// watchExit records the code go exits with and, when panics is set, what its runtime writes to fd 2 before that, for report to tell onPanic and onExit once go.run settles. Go's wasm_exec.js resolves go.run on a panic, after the runtime has written the trace through runtime.wasmWrite and called go.exit(2), so a rejection never comes.
function watchExit(go, panics) {
  let code = null;
  const exit = go.exit;
  go.exit = (c) => {
    code = c;
    exit.call(go, c);
  };
  const trace = panics ? traceStderr(go) : null;
  return {
    report(onPanic, onExit) {
      if (code === null) return;
      const panic = code !== 0 ? trace?.panic() : null;
      try {
        if (panic) onPanic({ ...panic, code });
      } finally {
        if (typeof onExit === "function") onExit(code);
      }
    },
  };
}

// A trace stops growing past traceLimit characters, as fatal errors list every goroutine.
const traceLimit = 1 << 20;
const panicHeader = /^(?:panic|fatal error): /;

// stderrSink takes what the runtime.wasmWrite running now writes to fd 2: the wasm_exec.js shared by every app on the page writes through the one globalThis.fs, so each app's import marks its own writes.
let stderrSink = null;
const teed = new WeakSet();

// traceStderr keeps the first panic: or fatal error: line go's runtime writes to fd 2 and the trace after it, while the console still prints everything.
function traceStderr(go) {
  const imports = go.importObject.gojs;
  const write = imports?.["runtime.wasmWrite"];
  if (typeof write !== "function") return null;
  const decoder = new TextDecoder();
  let line = "";
  let header = null;
  let stack = "";
  const sink = (buf) => {
    const text = decoder.decode(buf, { stream: true });
    if (header !== null) {
      if (stack.length < traceLimit) stack += text;
      return;
    }
    line += text;
    for (let nl; header === null && (nl = line.indexOf("\n")) >= 0; ) {
      const head = line.slice(0, nl);
      line = line.slice(nl + 1);
      if (panicHeader.test(head)) {
        header = head;
        stack = line;
        line = "";
      }
    }
  };
  imports["runtime.wasmWrite"] = (sp) => {
    const outer = stderrSink;
    stderrSink = sink;
    try {
      write(sp);
    } finally {
      stderrSink = outer;
    }
  };
  const fs = globalThis.fs;
  if (fs && !teed.has(fs)) {
    teed.add(fs);
    const writeSync = fs.writeSync;
    fs.writeSync = function (fd, buf) {
      if (fd === 2) stderrSink?.(buf);
      return writeSync.call(this, fd, buf);
    };
  }
  return {
    panic() {
      const message = header ?? (panicHeader.test(line) ? line : null);
      if (message === null) return null;
      return { message, stack: stack.slice(0, traceLimit).replace(/^\n+/, "").trimEnd() };
    },
  };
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
    wait: () => {
      if (launch) bar.removeAttribute?.("value");
    },
    close: () => {
      if (!launch) bar.remove();
      else bar.removeAttribute?.("value");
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

// How long a lazy chunk download may go without progress (no response yet,
// or no new bytes of its body) before a later loadChunk(name) call gives it
// up and requests the chunk anew. Progress, not age: a large chunk receiving
// bytes on a slow link is never aborted.
const CHUNK_STALL_MS = 10_000;

function chunkNow() {
  return typeof performance !== "undefined" && typeof performance.now === "function"
    ? performance.now()
    : Date.now();
}

function chunkWatch() {
  const controller = typeof AbortController === "function" ? new AbortController() : null;
  return { controller, at: chunkNow(), waiting: true };
}

function abortable(promise, signal) {
  if (!signal || !promise) return promise;
  if (signal.aborted) return Promise.reject(signal.reason);
  return new Promise((resolve, reject) => {
    const onAbort = () => reject(signal.reason);
    signal.addEventListener("abort", onAbort, { once: true });
    promise.then(resolve, reject).finally(() => signal.removeEventListener("abort", onAbort));
  });
}

// peekStream reads up to minBytes from stream without buffering the rest, and
// returns those bytes beside a stream that replays them followed by the tail.
async function peekStream(stream, minBytes, onEnd, onProgress) {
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
      onProgress?.();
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
        if (res.value.byteLength > 0) onProgress?.();
        controller.enqueue(res.value);
      }
    },
    cancel(reason) {
      return reader.cancel(reason);
    },
  });
  return { head, stream: replayed };
}

function primarySplitImports(baseImports, chunks) {
  const traps = chunks?.traps;
  return Object.assign({}, baseImports, {
    __nsgo: {
      unloadedTrap(slot) {
        const entry = traps && traps[slot];
        const sep = typeof entry === "string" ? entry.indexOf(":") : -1;
        const msg =
          sep > 0
            ? `nsgo: called unloaded lazy function ${entry.slice(sep + 1)} from chunk "${entry.slice(0, sep)}" (table slot ${slot})`
            : entry
              ? `nsgo: called unloaded lazy function ${entry} (table slot ${slot})`
              : `nsgo: called unloaded split function (table slot ${slot})`;
        console.error(msg);
        throw new Error(msg);
      },
    },
  });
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

async function fetchBinaryAsset(file, gzip, brotli, at, expectedRawSize) {
  const candidates = [];
  if (brotli && supportsDecompression("br")) candidates.push({ url: at(brotli), encoding: "br" });
  if (gzip && supportsDecompression("gzip")) candidates.push({ url: at(gzip), encoding: "gzip" });
  candidates.push({ url: at(file), encoding: "" });
  for (let i = 0; i < candidates.length; i++) {
    const c = candidates[i];
    try {
      const resp = await fetch(c.url);
      if (!resp.ok) {
        const err = new Error(`${c.url} could not be loaded (HTTP ${resp.status})`);
        err.httpStatus = resp.status;
        throw err;
      }
      let bytes = new Uint8Array(await resp.arrayBuffer());
      if (c.encoding && !(expectedRawSize > 0 && bytes.byteLength === expectedRawSize)) {
        const decoded = new Response(bytes).body.pipeThrough(new DecompressionStream(c.encoding));
        bytes = new Uint8Array(await new Response(decoded).arrayBuffer());
      }
      return bytes;
    } catch (err) {
      if (i === candidates.length - 1) throw err;
    }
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

function isSuspectChunkMismatchError(err) {
  return Boolean(
    err &&
      (err.httpStatus === 404 ||
        err.httpStatus === 410 ||
        err.invalidWasm === true ||
        err instanceof WebAssembly.CompileError),
  );
}

async function classifyChunkLoadError(name, entry, config, descriptorURL, err) {
  if (!descriptorURL || !isSuspectChunkMismatchError(err)) return err;
  try {
    const resp = await fetch(descriptorURL, { cache: "no-store" });
    if (!resp.ok) return err;
    const latest = await resp.json();
    if (!latest || typeof latest !== "object" || Array.isArray(latest)) return err;
    const latestEntry = latest.wasmChunks?.lazy?.[name];
    const chunkChanged =
      !latestEntry ||
      latestEntry.wasm !== entry.wasm ||
      (latestEntry.wasmBrotli ?? "") !== (entry.wasmBrotli ?? "") ||
      (latestEntry.wasmGzip ?? "") !== (entry.wasmGzip ?? "") ||
      (latestEntry.dict ?? "") !== (entry.dict ?? "");
    const releaseChanged =
      (typeof latest.wasm === "string" && latest.wasm !== config.wasm) ||
      (typeof latest.version === "string" &&
        typeof config.version === "string" &&
        config.version !== "" &&
        latest.version !== config.version);
    if (chunkChanged || releaseChanged) {
      return new ChunkVersionMismatchError(
        name,
        `nsgo: chunk "${name}" no longer matches the deployed release; reload required`,
        {
          cause: err,
          expected: entry.wasm,
          latest: typeof latestEntry?.wasm === "string" ? latestEntry.wasm : "",
          status: err.httpStatus,
        },
      );
    }
  } catch {
    // Keep the original error if the descriptor cannot be fetched or parsed.
  }
  return err;
}

async function initSplitChunks(config, at, descriptorURL, baseImports, primary, options = {}) {
  const chunks = config.wasmChunks;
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
  const stallMs = typeof options.chunkStallMs === "number" ? options.chunkStallMs : CHUNK_STALL_MS;
  const loaded = new Set();
  const inflight = new Map();
  let woffDictBytes = null;
  const tryChunk = (name, entry) => {
    const attempt = {
      aborted: false,
      watch: chunkWatch(),
      abort() {
        this.aborted = true;
        const err =
          typeof DOMException === "function"
            ? new DOMException(`chunk "${name}" made no progress`, "AbortError")
            : Object.assign(new Error(`chunk "${name}" made no progress`), { name: "AbortError" });
        this.watch.controller?.abort(err);
      },
    };
    const noopTimings = { fetchStart: 0, responseEnd: 0, compileEnd: 0 };
    const tasks = [instantiateWasm(entry, at, secImports, null, noopTimings, attempt.watch)];
    if (entry.dict) {
      tasks.push(
        fetchBinaryAsset(entry.dict, entry.dictGzip, entry.dictBrotli, at, 122784).then((bytes) => {
          if (!attempt.aborted) woffDictBytes = bytes;
        }),
      );
    }
    attempt.done = Promise.all(tasks);
    attempt.done.catch(() => {});
    return attempt;
  };
  return {
    chunkReady(name) {
      return !chunks.lazy[name] || loaded.has(name);
    },
    woffDict() {
      return woffDictBytes;
    },
    loadChunk(name) {
      const entry = chunks.lazy[name];
      if (!entry || loaded.has(name)) return Promise.resolve();
      const existing = inflight.get(name);
      if (existing) {
        const { tries } = existing;
        const watch = tries.attempt.watch;
        if (watch.waiting && chunkNow() - watch.at > stallMs) {
          const stalled = tries.attempt;
          tries.attempt = tryChunk(name, entry);
          stalled.abort();
        }
        return existing.promise;
      }
      const tries = { attempt: tryChunk(name, entry) };
      const promise = (async () => {
        for (;;) {
          const attempt = tries.attempt;
          try {
            await attempt.done;
            loaded.add(name);
            if (inflight.get(name)?.promise === promise) inflight.delete(name);
            return;
          } catch (err) {
            if (tries.attempt !== attempt) continue;
            if (inflight.get(name)?.promise === promise) inflight.delete(name);
            throw await classifyChunkLoadError(name, entry, config, descriptorURL, err);
          }
        }
      })();
      inflight.set(name, { promise, tries });
      return promise;
    },
  };
}

async function instantiateWasm(config, at, imports, report, timings, watch) {
  const candidates = wasmCandidates(config, at);
  const signal = watch?.controller?.signal;
  for (let i = 0; i < candidates.length; i++) {
    try {
      return await loadWasmCandidate(candidates[i], config.wasmSize, imports, report, timings, watch);
    } catch (err) {
      if (signal?.aborted || i === candidates.length - 1) throw err;
    }
  }
}

// wasmFetchInit matches the request mode and credentials of a same-origin
// <link rel="preload" as="fetch"> so WebKit and Chromium reuse the preload
// instead of issuing a second download. WebKit attaches an Origin header to
// same-origin crossorigin preloads that fetch() omits, so nsgo's index.html
// omits crossorigin and relies on matching no-cors/include on same-origin.
function wasmFetchInit(url) {
  if (typeof document === "undefined" || typeof location === "undefined") return undefined;
  if (!location.origin || location.origin === "null") return undefined;
  let parsed;
  try {
    parsed = new URL(url, location.href);
  } catch {
    return undefined;
  }
  if (parsed.origin !== location.origin) return undefined;
  const links = document.querySelectorAll?.('link[rel~="preload"][as="fetch" i]');
  if (!links) return undefined;
  for (const link of links) {
    let href = link.href;
    if (!href) {
      const attr = link.getAttribute?.("href");
      if (!attr) continue;
      try {
        href = new URL(attr, document.baseURI ?? location.href).href;
      } catch {
        continue;
      }
    }
    if (href !== parsed.href) continue;
    if (!link.hasAttribute?.("crossorigin")) {
      return { mode: "no-cors", credentials: "include" };
    }
    const cors = (link.getAttribute?.("crossorigin") ?? "").toLowerCase();
    if (cors === "use-credentials") {
      return { mode: "cors", credentials: "include" };
    }
    return undefined;
  }
  return undefined;
}

async function loadWasmCandidate(candidate, size, imports, report, timings, watch) {
  timings.fetchStart = markTime("nsgo:wasm-fetch-start");
  timings.responseEnd = 0;
  timings.compileEnd = 0;
  const signal = watch?.controller?.signal;
  const noteProgress = () => {
    if (watch) watch.at = chunkNow();
  };
  const init = wasmFetchInit(candidate.url);
  const fetchWithSignal = (extra) => {
    const opts = signal ? (extra ? { ...extra, signal } : { signal }) : extra;
    return abortable(opts ? fetch(candidate.url, opts) : fetch(candidate.url), signal);
  };
  let response;
  try {
    response = await fetchWithSignal(init);
    if (init?.mode === "no-cors" && response.type === "opaque") {
      response = await fetchWithSignal(undefined);
    }
    if (!response.ok) {
      const err = new Error(`${candidate.url} could not be loaded (HTTP ${response.status})`);
      err.httpStatus = response.status;
      throw err;
    }
    noteProgress();
    const type = response.headers.get("Content-Type")?.split(";")[0].trim().toLowerCase();
    if (type === "text/html" || type === "application/xhtml+xml") {
      response.body?.cancel?.().catch(() => {});
      const err = new Error(`${candidate.url} returned ${type} instead of WebAssembly`);
      err.httpStatus = response.status;
      err.invalidWasm = true;
      throw err;
    }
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
      if (watch) watch.waiting = false;
    };

    let result;
    try {
      let wasmStream = null;
      let decodeInJS = false;
      if (response.body) {
        if (candidate.encoding) {
          const peeked = await abortable(peekStream(response.body, wasmHeader.length, markResponseEnd, noteProgress), signal);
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
            transform(chunk, controller) {
              if (chunk?.byteLength > 0) noteProgress();
              controller.enqueue(chunk);
            },
            flush() { markResponseEnd(); },
          }));
        }
      }

      if (wasmStream) {
        const tracked = wasmStream.pipeThrough(new TransformStream({
          transform(chunk, controller) {
            noteProgress();
            loaded += chunk.byteLength;
            report?.({ loaded, total });
            controller.enqueue(chunk);
          },
          flush() { markResponseEnd(); },
        }));
        const canStream = typeof WebAssembly.instantiateStreaming === "function" &&
          (decodeInJS || candidate.encoding !== "" || type === "application/wasm");
        if (canStream) {
          result = await abortable(
            WebAssembly.instantiateStreaming(
              new Response(tracked, { headers: { "Content-Type": "application/wasm" } }), imports,
            ),
            signal,
          );
        } else {
          const bytes = await abortable(new Response(tracked).arrayBuffer(), signal);
          markResponseEnd();
          result = await WebAssembly.instantiate(bytes, imports);
        }
      } else {
        let bytes = await abortable(response.arrayBuffer(), signal);
        markResponseEnd();
        const view = new Uint8Array(bytes);
        if (candidate.encoding && !isWasmBytes(view)) {
          if (candidate.encoding === "gzip" && !isGzipBytes(view)) {
            throw new Error(`${candidate.url} is neither WebAssembly nor gzip`);
          }
          const decoded = new Response(bytes).body.pipeThrough(new DecompressionStream(candidate.encoding));
          bytes = await abortable(new Response(decoded).arrayBuffer(), signal);
        }
        loaded = bytes.byteLength;
        report?.({ loaded, total });
        result = await WebAssembly.instantiate(bytes, imports);
      }
    } catch (err) {
      if (signal?.aborted) {
        response.body?.cancel?.().catch(() => {});
        throw err;
      }
      if (err && typeof err === "object") {
        if (err.httpStatus === undefined) err.httpStatus = response.status;
        if (err.invalidWasm === undefined) err.invalidWasm = true;
      }
      throw err;
    }
    markResponseEnd();
    timings.compileEnd = markTime("nsgo:wasm-compile-end");
    return result;
  } finally {
    if (watch) watch.waiting = false;
  }
}

// openRealm makes the hidden iframe an app runs in, and loads into it the
// scripts its realm runs: each is the page's own file, which a policy
// allows where it allows any script.
//
// An offline release names page, an empty document of its own for the frame: a service worker serves the scripts of a frame showing it, and not those of an about:blank frame, which Chrome leaves uncontrolled.
async function openRealm(urls, page, isCancelled) {
  let frame = hiddenFrame();
  if (page) {
    const loaded = new Promise((resolve) => frame.addEventListener("load", resolve, { once: true }));
    frame.src = page;
    document.documentElement.append(frame);
    await loaded;
    if (isCancelled?.()) {
      frame.remove();
      return null;
    }
    // A host that refuses to be framed leaves the frame an error page, so the realm makes do with an about:blank one, as a release without web.offline does.
    if (frame.contentDocument?.URL !== page) {
      frame.remove();
      frame = hiddenFrame();
      page = null;
    }
  }
  if (isCancelled?.()) return null;
  if (!page) document.documentElement.append(frame);
  try {
    for (const url of urls) {
      if (isCancelled?.()) {
        frame.remove();
        return null;
      }
      await loadScript(url, frame.contentWindow);
    }
  } catch (err) {
    frame.remove();
    throw err;
  }
  if (isCancelled?.()) {
    frame.remove();
    return null;
  }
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
