import assert from 'node:assert/strict';
import { pathToFileURL } from 'node:url';
import { GitHub } from 'release-please';
import { readOnlyFetch } from './preview.mjs';
import { REPO } from './merged-candidates.mjs';
import { GATEWAY_PUBLICATION_JOBS, successfulRun } from './authorization-evidence.mjs';
import { waitForToolingCI } from './activation.mjs';

export const DEV_PUBLICATION_WORKFLOW = 'publish-ai-gateway-dev.yml';
export const DEV_PUBLICATION_JOB = 'Publish AI Gateway plugin to the dev catalog / Publish to catalog (dev)';
const OPS_PUBLICATION_WORKFLOW = 'publish-ai-gateway-ops.yml';
const PROD_PUBLICATION_WORKFLOW = 'publish-ai-gateway-prod.yml';
const OPS_PUBLICATION_JOB = 'Publish AI Gateway plugin to the ops catalog / Publish to catalog (ops)';

function canonicalMain(env) {
  assert.equal(env.GITHUB_REPOSITORY, 'grafana/ai-sdk');
  assert.equal(env.GITHUB_REF, 'refs/heads/main');
}

export function publicationCommit(env) {
  canonicalMain(env);
  assert.equal(env.GITHUB_EVENT_NAME, 'push');
  assert.match(env.GITHUB_SHA ?? '', /^[0-9a-f]{40}$/);
  return env.GITHUB_SHA;
}

export function promotionCommit(env) {
  canonicalMain(env);
  assert.equal(env.GITHUB_EVENT_NAME, 'workflow_dispatch');
  assert.match(env.GATEWAY_PROMOTED_COMMIT ?? '', /^[0-9a-f]{40}$/, 'the promoted commit must be a full commit SHA');
  return env.GATEWAY_PROMOTED_COMMIT;
}

export async function requireSourceCI(github, sha, options = {}) {
  return waitForToolingCI(github, sha, { ...options, jobs: GATEWAY_PUBLICATION_JOBS });
}

export async function requireDevPublication(github, sha) {
  return successfulRun(github, DEV_PUBLICATION_WORKFLOW, 'push', sha, 'main', [DEV_PUBLICATION_JOB]);
}

export async function requirePromotion(github, sha, previous) {
  assert.ok(previous === 'dev' || previous === 'ops', 'the previous publication must be dev or ops');
  const source = await requireSourceCI(github, sha, { attempts: 1 });
  if (previous === 'dev') return { source, dev: await requireDevPublication(github, sha) };

  const ops = await successfulRun(github, OPS_PUBLICATION_WORKFLOW, 'workflow_dispatch', sha, 'main', [OPS_PUBLICATION_JOB],
    { displayTitle: `Publish AI Gateway plugin (ops) ${sha}` });
  const path = `.github/workflows/${PROD_PUBLICATION_WORKFLOW}`;
  const { data } = await github.octokit.repos.getContent({ ...REPO, path, ref: sha }).catch(error => {
    if (error.status !== 404) throw error;
    throw new Error('choose a commit that includes the production publication workflow and its package source stamping', { cause: error });
  });
  assert.equal(data.type, 'file', `expected ${path} at ${sha}`);
  return { source, ops };
}

export async function main(env = process.env) {
  const promotion = env.GITHUB_EVENT_NAME === 'workflow_dispatch';
  const sha = promotion ? promotionCommit(env) : publicationCommit(env);
  assert.ok(env.GH_READ_TOKEN, 'an Actions read credential is required');
  const github = await GitHub.create({ ...REPO, defaultBranch: 'main', token: env.GH_READ_TOKEN, fetch: readOnlyFetch() });
  const evidence = promotion ? await requirePromotion(github, sha, env.GATEWAY_PREVIOUS_PUBLICATION) :
    await requireSourceCI(github, sha);
  console.log(JSON.stringify(evidence));
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main().catch(error => { console.error(error.message); process.exitCode = 1; });
}
