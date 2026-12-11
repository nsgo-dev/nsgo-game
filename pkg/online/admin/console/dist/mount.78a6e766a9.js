// Written by nsgo: the page runs the app.
import { mount } from "./nsgo.25e9492c87.js";
document.addEventListener("gesturestart", (e) => e.preventDefault());
mount(null, null, { config: {"version":"0.1.0","release":true,"base":"/admin/","wasm":"app.ef422c1274.wasm","wasmSize":20925248,"exec":"wasm_exec.0c949f4996.js","worker":"nsgo-worker.1ccbddb1a2.js","loader":"nsgo.25e9492c87.js","resources":{"THIRD_PARTY_NOTICES.txt":"THIRD_PARTY_NOTICES.c9af574fbb.txt"}} }).catch((e) => {
  console.error(e);
  const message = document.createElement("pre");
  message.textContent = "The app could not be loaded: " + e.message;
  message.style.cssText = "margin:20px;white-space:pre-wrap;font:13px ui-monospace,monospace;color:var(--nsgo-launch-ink)";
  document.body.append(message);
});
