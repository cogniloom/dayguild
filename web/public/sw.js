'use strict';
// Never persist user content, sign-in redirects, or API responses.
const version = 'dayguild-offline-v1';
self.addEventListener('install', event => {
    event.waitUntil(caches.open(version).then(async cache => {
        const response = await fetch('/offline.html', {credentials:'omit', redirect:'error', cache:'no-store'});
        if (!response.ok || !(await response.clone().text()).includes('dayguild-offline-page')) {
            throw new Error('Offline page unavailable');
        }
        await cache.put('/offline.html', response);
    }));
});
self.addEventListener('activate', event => {
    event.waitUntil(caches.keys().then(keys => Promise.all(keys
        .filter(key => key.startsWith('dayguild-offline-') && key !== version)
        .map(key => caches.delete(key)))));
});
self.addEventListener('fetch', event => {
    const request = event.request;
    const url = new URL(request.url);
    if (request.mode === 'navigate' && request.method === 'GET' &&
        url.origin === self.location.origin && url.pathname === '/' && !url.search) {
        event.respondWith(fetch(request).catch(async () =>
            (await caches.open(version)).match('/offline.html')));
    }
});
self.addEventListener('push', event => {
    // Lock screens are shared surfaces. Ignore even valid payload content.
    event.waitUntil(self.registration.showNotification('Dayguild', {
        body:'Open your workspace to see new activity.', icon:'/icon-192.png', tag:'dayguild-activity'
    }));
});
self.addEventListener('notificationclick', event => {
    event.notification.close();
    event.waitUntil(self.clients.openWindow('/#notifications'));
});
