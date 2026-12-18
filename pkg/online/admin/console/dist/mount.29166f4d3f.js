// Written by nsgo: the page runs the app.
import { mount } from "./nsgo.b22fb8e7ac.js";
document.addEventListener("gesturestart", (e) => e.preventDefault());
mount(null, null, { config: {"version":"0.1.0","release":true,"base":"/admin/","wasm":"app.3f8fdba00f.wasm","wasmSize":23176083,"exec":"wasm_exec.0c949f4996.js","worker":"nsgo-worker.5e998f04e4.js","loader":"nsgo.b22fb8e7ac.js","resources":{"THIRD_PARTY_NOTICES.txt":"THIRD_PARTY_NOTICES.221bc905e3.txt"}} }).catch((e) => {
  console.error(e);
  const message = document.createElement("pre");
  message.textContent = "The app could not be loaded: " + e.message;
  message.style.cssText = "margin:20px;white-space:pre-wrap;font:13px ui-monospace,monospace;color:var(--nsgo-launch-ink)";
  document.body.append(message);
});
