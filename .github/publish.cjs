// Decide once for the login, multi-platform push and release jobs.
module.exports = async function plan({ github, context, core, version, namespace, publish, request = fetch }) {
  if (!/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/.test(version) || version.length > 128) {
    throw new Error('Invalid release version');
  }
  const buildOnly = reason => {
    core.info(`Build only: ${reason}`);
    return { version, image: 'comicshelf-build-check', publish: false };
  };
  const { eventName, ref, sha, repo } = context;
  const manual = eventName === 'workflow_dispatch' && publish === 'true';
  if (eventName !== 'push' && !manual) return buildOnly('publication not requested');
  if (ref !== 'refs/heads/main') return buildOnly('only main can publish');
  const { data: head } = await github.rest.git.getRef({ ...repo, ref: 'heads/main' });
  if (head.object.sha !== sha) return buildOnly('main has advanced');
  try {
    await github.rest.git.getRef({ ...repo, ref: `tags/v${version}` });
    return buildOnly(`v${version} already exists`);
  } catch (error) {
    if (error.status !== 404) throw error;
  }
  const owner = namespace || repo.owner.toLowerCase();
  if (!/^[a-z0-9][a-z0-9_-]*$/.test(owner)) throw new Error('Invalid Docker Hub namespace');
  const image = `${owner}/comicshelf`;
  // A previous push may have succeeded even if creating the Git tag failed.
  const response = await request(`https://hub.docker.com/v2/repositories/${image}/tags/${version}`, {
    signal: AbortSignal.timeout(15000),
  });
  if (response.status === 200) {
    core.warning(`${image}:${version} exists without a Git tag. Check the previous release run before retrying.`);
    return buildOnly('Docker tag already exists');
  }
  const details = response.status === 404 && (await response.json()).errinfo;
  if (!details || details.namespace !== owner || details.repository !== 'comicshelf' || details.tag !== version) {
    throw new Error(`Cannot verify Docker Hub tag (${response.status})`);
  }
  return { version, image, publish: true };
};
