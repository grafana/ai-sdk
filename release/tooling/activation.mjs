import assert from 'node:assert/strict';
import { setTimeout as sleep } from 'node:timers/promises';
import { Manifest } from 'release-please';
import { SOURCE_JOBS, successfulRun } from './authorization-evidence.mjs';
import { REPO, REPOSITORY_ID, SHA, discoverMerged } from './merged-candidates.mjs';
import { readOnlyFetch } from './preview.mjs';
import { isPublished } from './publication.mjs';
import { MANIFEST, withRequirementUpdates } from './requirements.mjs';

export const GATEWAY_MODE = 'libraries-and-gateway';
const MODES = ['root', 'libraries', GATEWAY_MODE];

export function activationContext(env) {
  assert.ok(MODES.includes(env.RELEASE_LIBRARY_MODE), 'library publication is disabled');
  assert.equal(env.GITHUB_REPOSITORY, 'grafana/ai-sdk');
  assert.equal(env.GITHUB_EVENT_NAME, 'push');
  assert.equal(env.GITHUB_REF, 'refs/heads/main');
  assert.match(env.GITHUB_SHA ?? '', SHA);
  return env.RELEASE_LIBRARY_MODE;
}

export function selectInventory(inventory, mode) {
  assert.ok(MODES.includes(mode));
  if (mode === GATEWAY_MODE) return inventory;
  const candidates = inventory.candidates.filter(candidate => candidate.component !== 'ai-gateway');
  if (mode === 'libraries') return { ...inventory, candidates,
    withheld: inventory.candidates.filter(candidate => candidate.component === 'ai-gateway') };
  return { ...inventory, candidates: candidates.filter(candidate => candidate.component === '.').map(candidate => {
    assert.equal(candidate.prNumber, 490, 'root bootstrap only permits PR #490');
    assert.equal(candidate.mergeSha, 'c8e497f3ca45571ef57c3556ebde32a836e8b918');
    assert.equal(candidate.tag, 'v0.1.0-alpha.2');
    return candidate;
  }) };
}

export async function verifyProtections(github, approval, repositoryReader = github) {
  assert.ok(approval && Number.isSafeInteger(approval.id) && approval.id > 0 &&
    typeof approval.updatedAt === 'string' && Number.isFinite(Date.parse(approval.updatedAt)),
  'maintainer-approved tag ruleset ID and revision are required');
  const { data: repository } = await repositoryReader.octokit.repos.get(REPO);
  assert.equal(repository.id, REPOSITORY_ID);
  assert.equal(repository.allow_squash_merge, true, 'repository allow_squash_merge must be observable and match the release policy');
  assert.equal(repository.allow_merge_commit, false, 'repository allow_merge_commit must be observable and match the release policy');
  assert.equal(repository.allow_rebase_merge, false, 'repository allow_rebase_merge must be observable and match the release policy');
  assert.equal(repository.squash_merge_commit_title, 'PR_TITLE', 'repository squash_merge_commit_title must be observable and match the release policy');
  assert.equal(repository.squash_merge_commit_message, 'PR_BODY', 'repository squash_merge_commit_message must be observable and match the release policy');
  const rules = await github.octokit.paginate('GET /repos/{owner}/{repo}/rules/branches/{branch}', { ...REPO, branch: 'main' });
  assert.ok(rules.some(rule => rule.type === 'pull_request' && rule.parameters.required_approving_review_count >= 1),
    'main must require PR approval');
  const checks = rules.filter(rule => rule.type === 'required_status_checks');
  assert.ok(checks.some(rule => rule.parameters.strict_required_status_checks_policy), 'main must require current-base checks');
  for (const context of [...SOURCE_JOBS, 'release-readiness', 'check', 'Validate Changes']) {
    assert.ok(checks.some(rule => rule.parameters.required_status_checks.some(check =>
      check.context === context && check.integration_id === 15368)), `missing required GitHub Actions check: ${context}`);
  }
  const sets = await github.octokit.paginate('GET /repos/{owner}/{repo}/rulesets', { ...REPO, includes_parents: true });
  let immutable = false;
  for (const set of sets.filter(set => set.target === 'tag' && set.enforcement === 'active')) {
    const { data } = await github.octokit.request('GET /repos/{owner}/{repo}/rulesets/{ruleset_id}', { ...REPO, ruleset_id: set.id });
    if (data.id === approval.id && data.updated_at === approval.updatedAt &&
      data.conditions?.ref_name?.include?.includes('~ALL') && data.conditions.ref_name.exclude?.length === 0 &&
      (!Object.hasOwn(data, 'bypass_actors') || data.bypass_actors.length === 0) && ['update', 'deletion'].every(type => data.rules.some(rule => rule.type === type))) immutable = true;
  }
  assert.ok(immutable, 'approved immutable tag ruleset is absent, changed, or conflicts with its approval');
}

export async function waitForToolingCI(github, sha, { attempts = 60, wait = () => sleep(20_000), jobs = SOURCE_JOBS } = {}) {
  for (let attempt = 0; attempt < attempts; attempt++) {
    try { return await successfulRun(github, 'ci.yml', 'push', sha, 'main', jobs); }
    catch (error) {
      if (attempt === attempts - 1) throw error;
      await wait();
    }
  }
  throw new Error('source CI wait exhausted');
}

export function preparationTransport(beforeWrite, fetchImpl = globalThis.fetch) {
  const read = readOnlyFetch(fetchImpl);
  return async (url, options = {}) => {
    const target = new URL(url), method = (options.method ?? 'GET').toUpperCase();
    if (method === 'GET' || target.pathname === '/graphql') return read(url, options);
    assert.equal(target.origin, 'https://api.github.com');
    assert.equal(target.search, '');
    const route = decodeURIComponent(target.pathname).replace(/^\/repos\/grafana\/ai-sdk/, '');
    assert.ok(target.pathname.startsWith('/repos/grafana/ai-sdk/'));
    const body = options.body ? JSON.parse(options.body) : undefined;
    const branch = /^refs\/heads\/release-please--branches--main(?:--components--(?:providers|middleware)\/[a-z-]+)?$/;
    let allowed = method === 'POST' && ['/git/trees', '/git/commits', '/pulls'].includes(route);
    if (method === 'POST' && route === '/git/refs') allowed = branch.test(body.ref);
    if (method === 'PATCH' && route.startsWith('/git/refs/')) allowed = branch.test('refs/' + route.slice('/git/refs/'.length));
    if (method === 'PATCH' && /^\/pulls\/\d+$/.test(route)) allowed = true;
    if (method === 'POST' && /^\/issues\/\d+\/labels$/.test(route)) allowed = true;
    if (method === 'DELETE' && /^\/issues\/\d+\/labels\/autorelease: (?:pending|snooze)$/.test(route)) allowed = true;
    assert.ok(allowed, `preparation refused write: ${method} ${route}`);
    if (method === 'POST' && route === '/pulls') {
      assert.equal(body.base, 'main');
      assert.ok(branch.test('refs/heads/' + body.head.replace(/^grafana:/, '')));
    }
    if (route === '/git/commits') assert.ok(!body.author && !body.committer && !body.signature);
    await beforeWrite();
    const headers = new Headers(options.headers); headers.set('connection', 'close');
    const response = await fetchImpl(url, { ...options, headers, redirect: 'error', signal: AbortSignal.timeout(30_000) });
    if (response.ok && route === '/git/commits') {
      const commit = await response.clone().json();
      assert.equal(commit.verification?.verified, true, 'release App commit must be verified');
      assert.equal(commit.verification.reason, 'valid');
    }
    return response;
  };
}

const changelog = component => component === '.' ? 'CHANGELOG.md' : `${component}/CHANGELOG.md`;

function releasedLibraries(libraries, updates) {
  const paths = updates.map(update => update.path);
  assert.ok(paths.includes(MANIFEST), 'release must update the version manifest');
  const components = paths.filter(path => path !== MANIFEST).map(path => {
    const component = libraries.find(library => changelog(library) === path);
    assert.ok(component !== undefined, `release may only update the manifest and library changelogs: ${path}`);
    return component;
  });
  assert.ok(components.length > 0, 'release must include at least one library');
  return components.sort();
}

export async function prepareLibraries(github, expectedSha, mode) {
  assert.ok(mode === 'libraries' || mode === GATEWAY_MODE);
  const inventory = await discoverMerged(github);
  assert.equal(inventory.mainSha, expectedSha, 'main advanced before preparation');
  const config = await github.getFileJson('release-please-config.json', 'main');
  const libraries = Object.keys(config.packages).filter(path => mode === GATEWAY_MODE || path !== 'ai-gateway');
  const manifest = await Manifest.fromManifest(github, 'main', 'release-please-config.json', MANIFEST, {});
  manifest.lastReleaseSha = undefined;
  if (mode !== GATEWAY_MODE) delete manifest.repositoryConfig['ai-gateway'];
  for (const candidate of inventory.candidates) {
    if (Object.hasOwn(manifest.repositoryConfig, candidate.component) && !await isPublished(github, candidate)) {
      delete manifest.repositoryConfig[candidate.component];
    }
  }
  const candidates = await manifest.buildPullRequests();
  const open = await manifest.findOpenReleasePullRequests();
  const snoozed = await manifest.findSnoozedReleasePullRequests();
  const results = [];
  for (const candidate of candidates) {
    const components = releasedLibraries(libraries, candidate.updates);
    const requirements = await withRequirementUpdates(github, candidate, { config });
    manifest.alwaysUpdate = open.some(pr => pr.headBranchName === candidate.headRefName);
    const previous = !manifest.alwaysUpdate && snoozed.find(pr => pr.headBranchName === candidate.headRefName);
    if (previous && previous.body === candidate.body.toString()) continue;
    const result = await manifest.createOrUpdatePullRequest(candidate, open, []);
    if (result?.number > 0) {
      if (previous) await github.removeIssueLabels(['autorelease: snooze'], previous.number);
      results.push({ components, requirements, prNumber: result.number });
    }
  }
  return results;
}
