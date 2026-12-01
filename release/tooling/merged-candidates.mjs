import assert from 'node:assert/strict';
import { Manifest } from 'release-please';

export const REPO = { owner: 'grafana', repo: 'ai-sdk' };
export const REPOSITORY_ID = 1315458055;
export const BOT_ID = 332654929;
export const SHA = /^[a-f0-9]{40}$/;

function freeze(value) {
  if (value && typeof value === 'object') {
    Object.values(value).forEach(freeze);
    Object.freeze(value);
  }
  return value;
}

const COMBINED_DETAILS = /<details><summary>(?:([^:<]+): )?([^<]+)<\/summary>\n\n([\s\S]*?)\n<\/details>/g;

export function combinedNotes(body) {
  const section = (body ?? '').replaceAll('\r\n', '\n').split(/^---$/m)[1] ?? '';
  return new Map([...section.matchAll(COMBINED_DETAILS)].map(([, component, version, notes]) =>
    [`${component ?? ''}@${version}`, notes.trim()]));
}

export async function discoverMerged(github, component) {
  const before = (await github.octokit.repos.getCommit({ ...REPO, ref: 'main' })).data.sha;
  assert.match(before, SHA);
  const pulls = [];
  for await (const pr of github.pullRequestIterator('main', 'MERGED', Number.MAX_SAFE_INTEGER, false)) {
    pulls.push(structuredClone(pr));
  }
  const snapshot = Object.create(github);
  snapshot.pullRequestIterator = async function* () { yield* pulls; };
  const config = await github.getFileJson('release-please-config.json', 'main');
  if (component !== undefined) assert.ok(Object.hasOwn(config.packages, component), 'unregistered component');
  const manifest = await Manifest.fromManifest(snapshot, 'main', 'release-please-config.json',
    '.release-please-manifest.json', {}, component);
  const releases = await manifest.buildReleases();
  const candidates = [];
  const configsByParent = new Map();
  for (const release of releases) {
    const { data: pr } = await github.octokit.pulls.get({ ...REPO, pull_number: release.pullRequest.number });
    assert.equal(pr.merge_commit_sha, release.sha, 'discovered merge changed');
    const { data: commit } = await github.octokit.repos.getCommit({ ...REPO, ref: release.sha });
    const parents = commit.parents.map(parent => parent.sha);
    let candidateConfig = config;
    if (parents.length === 1 && SHA.test(parents[0])) {
      if (!configsByParent.has(parents[0])) {
        configsByParent.set(parents[0], await github.getFileJson('release-please-config.json', parents[0]));
      }
      candidateConfig = configsByParent.get(parents[0]);
    }
    const version = release.tag.version.toString();
    const raw = combinedNotes(pr.body).get(`${candidateConfig.packages[release.path]?.component ?? ''}@${version}`);
    candidates.push({
      repositoryId: REPOSITORY_ID, component: release.path, version,
      tag: release.tag.toString(), notes: raw ?? release.notes, name: release.name,
      draft: !!release.draft, prerelease: !!release.prerelease,
      prNumber: pr.number, headSha: pr.head.sha, mergeSha: release.sha,
      parents, treeSha: commit.commit.tree.sha,
      config: candidateConfig, pr,
    });
  }
  const after = (await github.octokit.repos.getCommit({ ...REPO, ref: 'main' })).data.sha;
  assert.equal(after, before, 'main advanced during discovery; discard the incomplete inventory');
  assert.deepEqual(await github.getFileJson('release-please-config.json', 'main'), config, 'release config changed');
  return freeze(JSON.parse(JSON.stringify({ mainSha: before, candidates })));
}

export function duplicateCandidates(candidates, published = new Set()) {
  return new Set(candidates.filter(candidate => candidates.some(other => other !== candidate &&
    (other.tag === candidate.tag || (other.component === candidate.component &&
      !published.has(other.tag) && !published.has(candidate.tag))))).map(candidate => candidate.prNumber));
}
