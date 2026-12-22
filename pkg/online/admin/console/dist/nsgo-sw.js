// Written by nsgo.
// Notifications with buttons: browsers show buttons only on a worker's
// notifications, so the page shows one with actions through this worker's
// registration, data.nsgo holding its ID, and the worker hears the click.
// It keeps each click until a page of the app takes it, so a click that
// opens the app anew reaches it as it starts.
const notificationScope = self.registration.scope;
const notificationStore = "nsgo-notifications:" + encodeURIComponent(notificationScope);
const notificationKey = new URL("_nsgo/notification-responses", notificationScope).href;
let notificationQueue = Promise.resolve();

// changeNotificationResponses runs change on the kept clicks, one change at
// a time, keeps the list it returns and answers what it answers.
function changeNotificationResponses(change) {
  const run = notificationQueue.then(async () => {
    const cache = await caches.open(notificationStore);
    const kept = await cache.match(notificationKey);
    const list = kept ? await kept.json() : [];
    const [next, answer] = change(list);
    if (next.length > 0) {
      await cache.put(notificationKey, new Response(JSON.stringify(next), {
        headers: { "Content-Type": "application/json" },
      }));
    } else if (kept) {
      await cache.delete(notificationKey);
    }
    return answer;
  });
  notificationQueue = run.catch(() => {});
  return run;
}

self.addEventListener("notificationclick", (event) => {
  const id = event.notification.data?.nsgo;
  if (typeof id !== "string") return;
  event.notification.close();
  const response = { id, action: event.action || "" };
  event.waitUntil((async () => {
    await changeNotificationResponses((list) => [[...list, response]]);
    const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    const pages = windows.filter((page) => page.url.startsWith(notificationScope));
    if (pages.length === 0) {
      await self.clients.openWindow(notificationScope);
      return;
    }
    // A press brings the app to the front; an action leaves it where it is.
    if (!response.action) {
      const page = pages.find((page) => page.focused) ?? pages[0];
      await page.focus().catch(() => {});
    }
    for (const page of pages) page.postMessage({ nsgo: "notification" });
  })());
});

self.addEventListener("message", (event) => {
  if (event.data?.nsgo !== "notification-take") return;
  event.waitUntil(changeNotificationResponses((list) => [[], list]).then((responses) => {
    if (responses.length > 0) event.source?.postMessage({ nsgo: "notification-responses", responses });
  }));
});
