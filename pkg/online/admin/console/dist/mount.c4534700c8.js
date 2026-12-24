// Written by nsgo: the page runs the app.
import { mount } from "./nsgo.317e08d678.js";
document.addEventListener("gesturestart", (e) => e.preventDefault());
mount(null, null, { config: {"version":"0.1.0","release":true,"base":"/admin/","wasm":"app.9df6e9d17a.wasm","wasmSize":24372587,"exec":"wasm_exec.0c949f4996.js","worker":"nsgo-worker.5e998f04e4.js","loader":"nsgo.317e08d678.js","resources":{"THIRD_PARTY_NOTICES.txt":"THIRD_PARTY_NOTICES.9df2ed9a15.txt"}} }).catch((e) => {
  console.error(e);
  const message = document.createElement("pre");
  message.textContent = "The app could not be loaded: " + e.message;
  message.style.cssText = "margin:20px;white-space:pre-wrap;font:13px ui-monospace,monospace;color:var(--nsgo-launch-ink)";
  document.body.append(message);
});
