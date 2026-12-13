import test from 'node:test';
import assert from 'node:assert/strict';
import edge from './page-edge.mjs';

test('edge only serves a validated cached body after authorization', async t => {
  let stored, pending, status = 200;
  const cache = { match:async () => stored?.clone(), put:async (k,v) => {stored=v;} };
  const ctx = {waitUntil(p){pending=p;}};
  const origCaches = globalThis.caches;
  t.after(()=>{globalThis.caches=origCaches;});
  globalThis.caches = {open:async()=>cache};
  const url='https://test.invalid/api/v1/sources/11111111-1111-1111-1111-111111111111/pages/1?v=1&cs_ticket=demo';
  const run=()=>edge.fetch(new Request(url,{headers:{Cookie:'cs_session=test'}}),{},ctx);
  const spy=t.mock.method(globalThis,'fetch',async req=>{
    assert.equal(req.headers.get('Cookie'),'cs_session=test');
    assert.equal(req.cache,'no-store');
    if (status>=400) return new Response('denied',{status});
    if(status===304) assert.equal(req.headers.get('if-none-match'),'"test"');
    return new Response(status===304?null:'image',{status,headers:{'X-ComicShelf-Page-Verified':'1','Content-Type':'image/webp',ETag:'"test"'}});
  });
  assert.equal((await run()).headers.get('X-ComicShelf-Edge'),'miss');
  await pending;
  status=304;
  const result=await run();
  assert.equal(result.headers.get('X-ComicShelf-Edge'),'hit');
  assert.equal(result.headers.get('CDN-Cache-Control'),'no-store');
  assert.equal(await result.text(),'image');
  for (status of [401,403,404,500]) assert.equal((await run()).status,status);
  assert.equal(spy.mock.callCount(),6);
});
