// Keeps the app itself available without a network. Articles are not cached yet.
import { version } from '$app/env';
import { assets, immutable } from '$app/manifest';
import { self } from '$app/service-worker';

const cacheName = 'app-' + version;
const paths = new Set([...immutable, ...assets].map((f) => new URL(f.path, self.registration.scope).pathname));

self.addEventListener('install', (e) => {
	e.waitUntil(
		caches
			.open(cacheName)
			.then((c) => c.addAll([...paths, '/']))
			.then(() => self.skipWaiting())
	);
});

self.addEventListener('activate', (e) => {
	e.waitUntil(
		(async () => {
			for (const key of await caches.keys()) if (key !== cacheName) await caches.delete(key);
			await self.clients.claim();
		})()
	);
});

self.addEventListener('fetch', (e) => {
	const url = new URL(e.request.url);
	if (e.request.method !== 'GET' || url.origin !== self.location.origin || url.pathname.startsWith('/api/')) return;
	if (paths.has(url.pathname)) {
		e.respondWith(caches.match(url.pathname).then((hit) => hit ?? fetch(e.request)));
	} else if (e.request.mode === 'navigate') {
		e.respondWith(fetch(e.request).catch(async () => (await caches.match('/')) ?? Response.error()));
	}
});
