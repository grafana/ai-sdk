import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { setLogger } from 'release-please';
import { parseConventionalCommits } from 'release-please/build/src/commit.js';
import { prepareCandidates, preview, readOnlyFetch } from './preview.mjs';

const config = JSON.parse(readFileSync(new URL('../../release-please-config.json', import.meta.url)));
const silent = Object.fromEntries(['debug', 'info', 'warn', 'error', 'trace'].map(level => [level, () => {}]));
setLogger(silent);

const modules = {
  'ai-gateway/go.mod': 'module github.com/grafana/ai-sdk/ai-gateway\n\nrequire github.com/grafana/ai-sdk v0.1.0-alpha.1\n\nreplace github.com/grafana/ai-sdk => ..\n',
  'providers/openai/go.mod': 'module github.com/grafana/ai-sdk/providers/openai\n\nrequire github.com/grafana/ai-sdk v0.1.0-alpha.1\n',
  'middleware/logger/go.mod': 'module github.com/grafana/ai-sdk/middleware/logger\n\nrequire github.com/grafana/ai-sdk v0.1.0-alpha.1\n',
};

function repository() {
  return {
    repository: { owner: 'grafana', repo: 'ai-sdk', defaultBranch: 'main' },
    octokit: { repos: { getCommit: async () => ({ data: { sha: 'base' } }) } },
    getFileJson: async path => path === 'release-please-config.json' ? config : { '.': '0.1.0-alpha.1' },
    async *releaseIterator() {},
    async *tagIterator() {},
    async *mergeCommitIterator() {
      yield { sha: 'a'.repeat(40), message: 'fix: root behavior', files: ['stream.go'] };
      yield { sha: 'b'.repeat(40), message: 'fix: provider behavior', files: ['providers/openai/model.go'] };
      yield { sha: 'c'.repeat(40), message: 'fix: middleware behavior', files: ['middleware/logger/logger.go'] };
      yield { sha: 'd'.repeat(40), message: 'fix: Gateway behavior', files: ['ai-gateway/pkg/gateway/gateway.go'] };
    },
    findFilesByFilenameAndRef: async () => Object.keys(modules),
    getFileContentsOnBranch: async path => ({ parsedContent: modules[path] }),
    buildChangeSet: async updates => new Map(updates.map(update => [
      update.path, { originalContent: modules[update.path] ?? '', content: modules[update.path] ? update.updater.updateContent(modules[update.path]) :
        update.path === '.release-please-manifest.json' ? update.updater.updateContent('{".":"0.1.0-alpha.1"}') : 'generated' },
    ])),
  };
}

test('pinned release-please selects root without downstream proposals', async () => {
  const candidates = await prepareCandidates(repository(), { path: '.' });
  assert.equal(candidates.length, 1);
  assert.equal(candidates[0].headRefName, 'release-please--branches--main');
  assert.deepEqual(candidates[0].updates.map(update => update.path), [
    'CHANGELOG.md', '.release-please-manifest.json',
  ]);
  assert.match(candidates[0].body.toString(), /root behavior/);
  assert.doesNotMatch(candidates[0].body.toString(), /provider behavior|middleware behavior/);
});

test('offline preview combines Gateway and libraries with released requirements', async () => {
  const { proposals } = await preview(repository());
  assert.deepEqual(proposals.map(proposal => proposal.branch), ['release-please--branches--main']);
  const [proposal] = proposals;
  assert.equal(proposal.title, 'chore: release main');
  assert.match(proposal.body, /<summary>ai-gateway: 0\.1\.0-alpha\.1<\/summary>[\s\S]*Gateway behavior/);
  const changes = new Map(proposal.changes.map(change => [change.path, change]));
  assert.deepEqual([...changes.keys()].sort(), [
    '.release-please-manifest.json', 'CHANGELOG.md', 'ai-gateway/CHANGELOG.md', 'ai-gateway/go.mod',
    'middleware/logger/CHANGELOG.md', 'middleware/logger/go.mod', 'providers/openai/CHANGELOG.md', 'providers/openai/go.mod',
  ]);
  assert.equal(JSON.parse(changes.get('.release-please-manifest.json').after)['ai-gateway'], '0.1.0-alpha.1');
  const gateway = changes.get('ai-gateway/go.mod');
  assert.equal(gateway.after, gateway.before.replace('require github.com/grafana/ai-sdk v0.1.0-alpha.1',
    'require github.com/grafana/ai-sdk v0.1.0-alpha.2'));
});

test('unknown component fails instead of returning a misleading empty preview', async () => {
  await assert.rejects(prepareCandidates(repository(), { path: 'providers/typo' }), /unregistered/);
});

test('preview refuses a branch that advances while candidates are built', async () => {
  const github = repository();
  let reads = 0;
  github.octokit.repos.getCommit = async () => ({ data: { sha: String(reads++) } });
  await assert.rejects(preview(github, { path: '.' }), /advanced/);
});

test('preview reports source revision and generated contents', async () => {
  const result = await preview(repository(), { path: '.' });
  assert.equal(result.sha, 'base');
  assert.equal(result.proposals.length, 1);
  assert.deepEqual(result.proposals[0].changes.map(change => change.path), [
    'CHANGELOG.md', '.release-please-manifest.json', 'ai-gateway/go.mod', 'middleware/logger/go.mod', 'providers/openai/go.mod',
  ]);
  assert.match(result.proposals[0].changes[4].after, /github.com\/grafana\/ai-sdk v0\.1\.0-alpha\.2\n/);
});

test('read-only transport blocks writes, GraphQL mutations, and other hosts', async () => {
  const sent = [];
  const fetch = readOnlyFetch(async (url, options) => { sent.push({ url, options }); });
  await fetch('https://api.github.com/repos/grafana/ai-sdk');
  await fetch('https://api.github.com/graphql', {
    method: 'POST', body: JSON.stringify({ query: 'query { viewer { login } }' }),
  });
  for (const [url, options] of [
    ['https://api.github.com/repos/grafana/ai-sdk/pulls', { method: 'POST' }],
    ['https://api.github.com/graphql', { method: 'POST', body: JSON.stringify({ query: 'mutation { createPullRequest { id } }' }) }],
    ['https://api.github.com/graphql', { method: 'POST', body: JSON.stringify({ query: 'query { viewer { login } } mutation { deleteRef { id } }' }) }],
    ['https://example.com/', {}],
    ['https://api.github.com/repos/grafana/ai-sdk/git/refs/tags/v1', { method: 'DELETE' }],
  ]) {
    await assert.rejects(fetch(url, options), /refused/);
  }
  assert.equal(sent.length, 2);
  assert.ok(sent.every(request => request.options.redirect === 'error'));
});

test('pinned parser recovers from a malformed dependency body without losing release metadata', () => {
  const commit = {
    sha: 'd'.repeat(40), files: ['package.json'],
    message: 'fix(deps): update dependencies\n\n[link](https://example.com/\n\n' +
      'BREAKING CHANGE: required API changed\nRelease-As: 1.2.3\nRefs: #42',
  };
  const diagnostics = [];
  const logger = { ...silent, debug: message => diagnostics.push(message) };
  const [parsed] = parseConventionalCommits([commit], logger).filter(entry => entry.type === 'fix');
  assert.deepEqual(diagnostics, []);
  assert.ok(parsed);
  assert.equal(parsed.scope, 'deps');
  assert.equal(parsed.breaking, true);
  assert.deepEqual(parsed.notes, [
    { title: 'BREAKING CHANGE', text: 'required API changed' },
    { title: 'RELEASE AS', text: '1.2.3' },
  ]);
  assert.deepEqual(parsed.references, [{ prefix: '#', action: 'Refs', issue: '42' }]);
});

test('supported commit override recovers intent after a parser diagnostic', () => {
  const commit = {
    sha: 'd'.repeat(40), files: ['package.json'],
    message: 'fix(deps: update dependencies\n\nDependency changelog',
  };
  const diagnostics = [];
  const logger = { ...silent, debug: message => diagnostics.push(message) };
  assert.deepEqual(parseConventionalCommits([commit], logger), []);
  assert.ok(diagnostics.some(message => message.startsWith(`commit could not be parsed: ${commit.sha} `)));
  diagnostics.length = 0;
  commit.pullRequest = {
    body: 'Original description\n\nBEGIN_COMMIT_OVERRIDE\nfix(deps): update dependencies\nEND_COMMIT_OVERRIDE',
  };
  const parsed = parseConventionalCommits([commit], logger);
  assert.equal(parsed.length, 1);
  assert.equal(parsed[0].type, 'fix');
  assert.equal(parsed[0].scope, 'deps');
  assert.equal(parsed[0].bareMessage, 'update dependencies');
  assert.deepEqual(diagnostics, []);
});
