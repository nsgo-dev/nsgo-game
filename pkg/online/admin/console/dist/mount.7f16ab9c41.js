// Written by nsgo: the page runs the app.
import { mount } from "./nsgo.2fc7bce8c7.js";
document.addEventListener("gesturestart", (e) => e.preventDefault());
mount(null, null, { config: {"version":"0.1.0","release":true,"base":"/admin/","wasm":"app.84d244b777.wasm","wasmSize":20676204,"exec":"wasm_exec.0c949f4996.js","worker":"nsgo-worker.1ccbddb1a2.js","loader":"nsgo.2fc7bce8c7.js","resources":{"THIRD_PARTY_NOTICES.txt":"THIRD_PARTY_NOTICES.3a1a151b3e.txt"}} }).catch((e) => {
  console.error(e);
  const message = document.createElement("pre");
  message.textContent = "The app could not be loaded: " + e.message;
  message.style.cssText = "margin:20px;white-space:pre-wrap;font:13px ui-monospace,monospace;color:var(--nsgo-launch-ink)";
  document.body.append(message);
});
