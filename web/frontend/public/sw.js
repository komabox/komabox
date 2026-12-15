// Minimal service worker: keeps the web UI installable as a PWA without
// caching API responses or promising offline support.
self.addEventListener("fetch", () => {});
