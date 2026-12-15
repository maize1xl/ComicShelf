const { test } = require('node:test');
const assert = require('node:assert/strict');
const plan = require('./publish.cjs');
const sync = require('./release.cjs');
const version = '1.2.3';
const context = { eventName: 'push', ref: 'refs/heads/main', sha: 'a'.repeat(40),
  repo: { owner: 'Example', repo: 'ComicShelf' }, runId: 10 };
const core = { info() {}, warning() {}, summary: { addLink() { return this; }, write() {} } };
const missing = () => { throw Object.assign(new Error('not found'), {status: 404}); };
function setup(options = {}) {
  const git = { getRef: async ({ref}) => {
    if (ref === 'heads/main') return {data: {object: {sha: context.sha}}};
    assert.equal(ref, 'tags/v1.2.3');
    return missing();
  }};
  const request = async url => {
    const namespace = options.namespace || 'example';
    assert.equal(url, `https://hub.docker.com/v2/repositories/${namespace}/comicshelf/tags/${version}`);
    return Response.json({errinfo: {namespace, repository: 'comicshelf', tag: version}}, {status: 404});
  };
  return { github: {rest: {git}}, context, core, version, request, ...options };
}
for (const [eventName, ref, publish] of [
  ['pull_request', 'refs/pull/4/merge', 'true'], ['pull_request', context.ref, 'true'],
  ['workflow_dispatch', context.ref, 'false'], ['workflow_dispatch', 'refs/heads/dev', 'true'],
  ['push', 'refs/heads/dev', ''],
]) {
  test(`build only: ${eventName} ${ref} ${publish}`, async () => {
    const result = await plan(setup({context: {...context, eventName, ref}, publish, github: null, request: assert.fail}));
    assert.equal(result.publish, false);
  });
}
test('new main version publishes to the lowercase owner', async () => {
  assert.deepEqual(await plan(setup()), {version, image: 'example/comicshelf', publish: true});
});
test('manual main publish honors namespace', async () => {
  const result = await plan(setup({context: {...context, eventName: 'workflow_dispatch'}, publish: 'true', namespace: 'team'}));
  assert.deepEqual(result, {version, image: 'team/comicshelf', publish: true});
});
test('existing Git tag skips publication even on manual retry', async () => {
  const args = setup({context: {...context, eventName: 'workflow_dispatch'}, publish: 'true', request: assert.fail});
  args.github.rest.git.getRef = async () => ({data: {object: {sha: context.sha}}});
  assert.equal((await plan(args)).publish, false);
});
test('outdated main run cannot publish', async () => {
  assert.equal((await plan(setup({context: {...context, sha: 'old'}, request: assert.fail}))).publish, false);
});
test('orphan Docker tag is never overwritten', async () => {
  assert.equal((await plan(setup({request: async () => Response.json({})}))).publish, false);
});
test('unexpected registry or repository errors fail closed', async () => {
  for (const status of [403, 404, 429, 500]) {
    await assert.rejects(plan(setup({request: async () => Response.json({}, {status})})), /Cannot verify/);
  }
  const args = setup();
  args.github.rest.git.getRef = async ({ref}) => {
    if (ref === 'heads/main') return {data: {object: {sha: context.sha}}};
    throw Object.assign(new Error('denied'), {status: 403});
  };
  await assert.rejects(plan(args), /denied/);
});
test('reject invalid Docker names and versions', async () => {
  await assert.rejects(plan(setup({namespace: 'bad/name'})), /namespace/);
  await assert.rejects(plan(setup({version: '1.2.3\nlatest'})), /version/);
});
test('release requires a digest, binds the tag to the built commit and records the image', async t => {
  const args = setup();
  const {image} = await plan(args);
  const before = process.env;
  t.after(() => { process.env = before; });
  process.env = {...before, VERSION: version, IMAGE: image, DIGEST: ''};
  const calls = [];
  args.github.rest.git.createRef = async ({ref, sha}) => calls.push([ref, sha]);
  args.github.rest.repos = {getReleaseByTag: missing, createRelease: async release => {
    calls.push(release);
    return {data: {html_url: 'https://example.org/release'}};
  }};
  await assert.rejects(sync(args), /digest/);
  assert.deepEqual(calls, []);
  process.env.DIGEST = `sha256:${'b'.repeat(64)}`;
  await sync(args);
  assert.deepEqual(calls[0], ['refs/tags/v1.2.3', context.sha]);
  assert.equal(calls[1].target_commitish, context.sha);
  assert.ok(calls[1].body.includes(`${image}@${process.env.DIGEST}`));
});
