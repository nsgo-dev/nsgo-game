// Written by nsgo: the page runs the app.
import { mount } from "./nsgo.2fc7bce8c7.js";
document.addEventListener("gesturestart", (e) => e.preventDefault());
mount(null, null, { config: {"version":"0.1.0","release":true,"base":"/admin/","wasm":"app.be3c3b5d23.wasm","wasmSize":21761551,"exec":"wasm_exec.0c949f4996.js","worker":"nsgo-worker.1ccbddb1a2.js","loader":"nsgo.2fc7bce8c7.js","resources":{"THIRD_PARTY_NOTICES.txt":"THIRD_PARTY_NOTICES.0619f8a1f4.txt"}} }).catch((e) => {
  console.error(e);
  const message = document.createElement("pre");
  message.textContent = "The app could not be loaded: " + e.message;
  message.style.cssText = "margin:20px;white-space:pre-wrap;font:13px ui-monospace,monospace;color:var(--nsgo-launch-ink)";
  document.body.append(message);
});
