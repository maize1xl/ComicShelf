// Called by actions/github-script. Keep version tags tied to the built commit.
module.exports = async ({ github, context, core, mode = 'sync' }) => {
  const { owner, repo } = context.repo;
  const { VERSION: version, IMAGE: image, DIGEST: digest } = process.env;
  if (!/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/.test(version || '')) {
    throw new Error('Invalid release version');
  }
  const tag = `v${version}`;
  let ref;
  try {
    ref = (await github.rest.git.getRef({ owner, repo, ref: `tags/${tag}` })).data;
  } catch (error) {
    if (error.status !== 404) throw error;
  }
  if (ref) {
    let object = ref.object;
    while (object.type === 'tag') {
      object = (await github.rest.git.getTag({ owner, repo, tag_sha: object.sha })).data.object;
    }
    if (object.type !== 'commit' || object.sha !== context.sha) {
      throw new Error(`${tag} already points to a different commit. Bump the version before publishing; existing tags will not be moved.`);
    }
  }
  if (mode === 'validate') return;
  if (!/^[a-z0-9][a-z0-9_-]*\/comicshelf$/.test(image || '') || !/^sha256:[a-f0-9]{64}$/.test(digest || '')) {
    throw new Error('Missing or invalid published image/digest');
  }
  const start = '<!-- comicshelf-image:start -->';
  const end = '<!-- comicshelf-image:end -->';
  const url = `${context.serverUrl || 'https://github.com'}/${owner}/${repo}`;
  const block = [
    start,
    '## Docker 镜像',
    '',
    `- 版本镜像：\`${image}:${version}\``,
    '- 支持平台：`linux/amd64`、`linux/arm64`',
    `- 镜像清单摘要：\`${digest}\``,
    `- 源码提交：\`${context.sha}\``,
    `- [Docker Hub](https://hub.docker.com/r/${image})`,
    `- [构建与发布记录](${url}/actions/runs/${context.runId})`,
    '',
    '```bash',
    `docker pull ${image}:${version}`,
    '# 按摘要拉取固定构建：',
    `docker pull ${image}@${digest}`,
    '```',
    '',
    `完整介绍、部署和使用方法：[GitHub README](${url}/blob/${tag}/README.md)。`,
    '镜像需要 PostgreSQL；请按 README 配置数据库和只读漫画目录。',
    '`latest` 会跟随后续发布更新，长期部署建议固定版本或摘要。',
    end,
  ].join('\n');
  if (!ref) {
    await github.rest.git.createRef({ owner, repo, ref: `refs/tags/${tag}`, sha: context.sha });
  }
  let release;
  try {
    release = (await github.rest.repos.getReleaseByTag({ owner, repo, tag })).data;
  } catch (error) {
    if (error.status !== 404) throw error;
  }
  let result;
  if (release) {
    const body = release.body || '';
    const left = body.indexOf(start);
    const right = body.indexOf(end, left);
    if ((left >= 0) !== (right >= 0)) throw new Error('Release image section markers are incomplete');
    const updated = left >= 0
      ? body.slice(0, left) + block + body.slice(right + end.length)
      : `${body}\n\n${block}`.trim();
    result = await github.rest.repos.updateRelease({ owner, repo, release_id: release.id, body: updated });
  } else {
    result = await github.rest.repos.createRelease({
      owner, repo, tag_name: tag, target_commitish: context.sha,
      name: `ComicShelf ${tag}`, body: block, draft: false,
      prerelease: version.includes('-'), generate_release_notes: true,
    });
  }
  core.info(`Release synchronized: ${result.data.html_url}`);
  await core.summary.addLink(`ComicShelf ${tag}`, result.data.html_url).write();
};
