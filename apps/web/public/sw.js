// vabobd chat service worker — placeholder (PWA shell only).
//
// Caches only the static app shell ("/" and "/manifest.webmanifest") on
// install. It NEVER caches /v1/* API responses — chat data must always be
// fetched fresh from the backend.
//
// TODO: push handling (Web Push) + full chat UI are the next step.

const CACHE_NAME = "vabobd-chat-shell-v1";
const SHELL_URLS = ["/", "/manifest.webmanifest"];

self.addEventListener("install", (event) => {
  event.waitUntil(
    caches
      .open(CACHE_NAME)
      .then((cache) => cache.addAll(SHELL_URLS))
      .then(() => self.skipWaiting()),
  );
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) =>
        Promise.all(
          keys.filter((key) => key !== CACHE_NAME).map((key) => caches.delete(key)),
        ),
      )
      .then(() => self.clients.claim()),
  );
});

self.addEventListener("fetch", (event) => {
  const url = new URL(event.request.url);

  // Never cache API responses.
  if (url.pathname.startsWith("/v1/")) {
    return;
  }

  // Cache-first only for the static app shell; everything else goes to network.
  if (SHELL_URLS.includes(url.pathname)) {
    event.respondWith(
      caches.match(event.request).then(
        (cached) =>
          cached ??
          fetch(event.request).then((response) => {
            const copy = response.clone();
            caches.open(CACHE_NAME).then((cache) => cache.put(event.request, copy));
            return response;
          }),
      ),
    );
  }
});
