// Same-origin edge worker. Never serve a cached image without fresh origin authorization.
export default {
  async fetch(request, env, ctx) {
    const url = new URL(request.url);
    if (request.method !== 'GET' || !/^\/api\/v1\/sources\/[a-f0-9-]{36}\/pages\/[1-9]\d*$/.test(url.pathname) ||
        !url.searchParams.get('cs_ticket') || request.headers.has('Authorization') || !request.headers.has('Cookie')) return fetch(request);
    const key = new Request(url.origin + url.pathname + '?v=' + encodeURIComponent(url.searchParams.get('v') || ''));
    let cache, hit;
    try {
      cache = await caches.open('comicshelf-private-pages-v1');
      hit = await cache.match(key);
    } catch { /* An unavailable cache must not prevent origin reads. */ }
    const headers = new Headers({Cookie: request.headers.get('Cookie')});
    if (hit?.headers.get('ETag')) headers.set('If-None-Match', hit.headers.get('ETag'));
    const origin = await fetch(new Request(request.url, {headers, redirect:'manual', cache:'no-store'}));
    if (origin.headers.get('X-ComicShelf-Page-Verified') !== '1') return origin;
    const etag = origin.headers.get('ETag');
    const reuse = hit && origin.status === 304 && etag && etag === hit.headers.get('ETag');
    if (!reuse && (origin.status !== 200 || origin.headers.get('Content-Type') !== 'image/webp' || !etag)) return origin;
    const clientHeaders = new Headers({'Content-Type':'image/webp','Cache-Control':'private, no-store','CDN-Cache-Control':'no-store', 'X-ComicShelf-Resource':'page','X-ComicShelf-Edge':reuse?'hit':'miss','X-Content-Type-Options':'nosniff', 'Vary':'Cookie, Authorization', ETag:etag});
    if (!reuse && cache) {
      const internal = new Response(origin.clone().body,{headers:{'Content-Type':'image/webp',ETag:etag,'Cache-Control':'max-age=600'}});
      ctx.waitUntil(cache.put(key,internal).catch(()=>{}));
    }
    return new Response(reuse ? hit.body : origin.body,{headers:clientHeaders});
  }
};
