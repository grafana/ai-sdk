import { spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { claudeLaunchCommand, isLiteralClaudeModel, isSafeCatalogURL } from './claudeCodeRecipe';

const url =
  "https://grafana.example/my'path&$(printf${IFS}BAD)!/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default/modelcatalogs/team";
const model = "provider/model@v1+preview's `printf BAD` $(printf BAD);!";

const bash = { name: 'Bash', executable: '/bin/bash', args: ['--noprofile', '--norc', '-s'] };
const zsh = { name: 'Zsh', executable: '/bin/zsh', args: ['-f', '-s'] };
const shellProfiles = process.platform === 'darwin' ? [bash, zsh] : [bash];

type ShellProfile = typeof bash;

function runInShell(shell: ShellProfile, script: string, token?: string) {
  const bin = mkdtempSync(join(tmpdir(), 'gateway-claude-recipe-'));
  try {
    writeFileSync(
      join(bin, 'claude'),
      `#!/bin/sh
printf '%s\\n' "$#" "$@" "$ANTHROPIC_BASE_URL" "$ANTHROPIC_MODEL" "$ANTHROPIC_DEFAULT_HAIKU_MODEL"
printf '%s\\n' "\${ANTHROPIC_API_KEY-unset}" "\${ANTHROPIC_CUSTOM_HEADERS-unset}" "\${CLAUDE_CODE_USE_VERTEX-unset}"
printf '%s\\n' "\${GRAFANA_SERVICE_ACCOUNT_TOKEN-unset}" "$ANTHROPIC_AUTH_TOKEN"
printf '%s\\n' "$CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC" "$CLAUDE_CODE_ENABLE_TELEMETRY" "$CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY"
printf '%s\\n' "$AGENTO11Y_ENDPOINT" "$AGENTO11Y_CONTENT_CAPTURE_MODE" "$AGENTO11Y_GUARDS_ENABLED" "$OTEL_EXPORTER_OTLP_ENDPOINT"
`,
      { mode: 0o700 }
    );
    return spawnSync(shell.executable, shell.args, {
      input: script,
      encoding: 'utf-8',
      env: {
        PATH: bin,
        ANTHROPIC_BASE_URL: 'https://ordinary.example',
        ANTHROPIC_API_KEY: 'preexisting-key',
        ANTHROPIC_AUTH_TOKEN: 'preexisting-auth',
        ANTHROPIC_CUSTOM_HEADERS: 'preexisting-headers',
        CLAUDE_CODE_USE_VERTEX: '1',
        ANTHROPIC_MODEL: 'ordinary-model',
        AGENTO11Y_ENDPOINT: 'https://existing-capture.example',
        AGENTO11Y_CONTENT_CAPTURE_MODE: 'full',
        AGENTO11Y_GUARDS_ENABLED: 'true',
        OTEL_EXPORTER_OTLP_ENDPOINT: 'https://existing-otlp.example',
        ...(token !== undefined && { GRAFANA_SERVICE_ACCOUNT_TOKEN: token }),
      },
    });
  } finally {
    rmSync(bin, { recursive: true, force: true });
  }
}

describe.each(shellProfiles)('Claude Code launch recipe in $name', (shell) => {
  describe.each([
    { label: 'Direct launch', mode: undefined, argv: ['--safe-mode'] },
    { label: 'Existing capture launch', mode: 'existingCapture' as const, argv: ['--setting-sources', 'user'] },
  ])('$label', ({ mode, argv }) => {
    test('passes every quoted value verbatim and leaves the parent shell unchanged', () => {
      const tokenMarker = 'synthetic-token-sentinel';
      const token = `${tokenMarker} with '$quotes' and $(printf BAD)!`;
      const launch = claudeLaunchCommand(url, model, mode);
      expect(launch).not.toContain(tokenMarker);
      const result = runInShell(
        shell,
        `set -x\n${launch}\nset +x\nprintf '%s\\n' "$ANTHROPIC_BASE_URL" "$ANTHROPIC_MODEL" "$ANTHROPIC_API_KEY" "$ANTHROPIC_AUTH_TOKEN" "$GRAFANA_SERVICE_ACCOUNT_TOKEN"`,
        token
      );
      expect(result.error).toBeUndefined();
      expect(result.status).toBe(0);
      expect(result.stderr).not.toContain(tokenMarker);
      expect(result.stdout.trimEnd().split('\n')).toEqual([
        `${argv.length}`,
        ...argv,
        url,
        model,
        model,
        'unset',
        'unset',
        'unset',
        'unset',
        token,
        '1',
        '0',
        '0',
        'https://existing-capture.example',
        'full',
        'true',
        'https://existing-otlp.example',
        'https://ordinary.example',
        'ordinary-model',
        'preexisting-key',
        'preexisting-auth',
        token,
      ]);
    });

    test.each([undefined, ''])('never launches with a missing or empty token (%p)', (token) => {
      const result = runInShell(shell, claudeLaunchCommand(url, model, mode), token);
      expect(result.error).toBeUndefined();
      expect(result.status).not.toBe(0);
      expect(result.stdout).toBe('');
      expect(result.stderr).toContain('Load your approved Grafana token locally first');
    });

    test.each(['ANTHROPIC_BASE_URL', 'ANTHROPIC_API_KEY'])(
      'never launches when clearing or setting %s fails',
      (variable) => {
        const token = 'synthetic-local-bearer';
        const result = runInShell(
          shell,
          `set -x\nreadonly ${variable}\n${claudeLaunchCommand(url, model, mode)}\nlaunch_status=$?\nset +x\n` +
            `printf '%s\\n' "$ANTHROPIC_BASE_URL" "$ANTHROPIC_MODEL" "$ANTHROPIC_API_KEY"\nexit "$launch_status"`,
          token
        );
        expect(result.error).toBeUndefined();
        expect(result.status).not.toBe(0);
        expect(result.stderr).toContain(variable);
        expect(result.stderr).not.toContain(token);
        expect(result.stdout.trimEnd().split('\n')).toEqual([
          'https://ordinary.example',
          'ordinary-model',
          'preexisting-key',
        ]);
      }
    );
  });
});

describe('Claude Code recipe inputs', () => {
  test.each([
    [url, true],
    ['http://localhost:3000/subpath/catalog', true],
    ['http://127.0.0.1:7890/catalog', true],
    ['http://[::1]:7890/catalog', true],
    ['http://grafana.example/catalog', false],
    ['http://localhost.grafana.example/catalog', false],
    ['https://username:password@grafana.example/catalog', false],
    ['https://grafana.example/catalog?query=value', false],
    ['https://grafana.example/catalog#fragment', false],
    ['https://grafana.example/cata\nlog', false],
    ['//grafana.example/catalog', false],
  ])('only permits a secure catalog URL for the bearer: %s', (value, expected) => {
    expect(isSafeCatalogURL(value)).toBe(expected);
  });

  test.each([
    [model, true],
    ['provider/model@v1+preview', true],
    ['haiku', false],
    ['Opus', false],
    ['opusplan', false],
    ['alias[1m]', false],
    ['alias\nnewline', false],
  ])('only offers selectors Claude Code can use literally: %s', (value, expected) => {
    expect(isLiteralClaudeModel(value)).toBe(expected);
  });
});
