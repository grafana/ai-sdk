import React, { useRef, useState } from 'react';
import { css } from '@emotion/css';
import type { GrafanaTheme2 } from '@grafana/data';
import { config } from '@grafana/runtime';
import { Alert, Button, Stack, Text, TextLink, useStyles2 } from '@grafana/ui';
import { claudeAccessRequest, claudeLaunchCommand, getClaudeSetupBlock, grafanaTokenEnv } from './claudeCodeRecipe';

function CopyPreviewText({
  label,
  text,
  primary = false,
  onFailure,
}: {
  label: string;
  text: string;
  primary?: boolean;
  onFailure?: () => void;
}) {
  const [status, setStatus] = useState<'copying' | 'copied' | 'failed'>();

  async function copy() {
    setStatus('copying');
    try {
      await navigator.clipboard.writeText(text);
      setStatus('copied');
    } catch {
      setStatus('failed');
      onFailure?.();
    }
  }

  return (
    <Stack alignItems="center" gap={1} wrap="wrap">
      <Button
        icon="copy"
        variant={primary ? 'primary' : 'secondary'}
        size="sm"
        onClick={copy}
        disabled={status === 'copying'}
      >
        {label}
      </Button>
      <span role="status">
        {status === 'copying' && 'Copying…'}
        {status === 'copied' && 'Copied to clipboard.'}
        {status === 'failed' && 'Could not copy. Select and copy the text manually.'}
      </span>
    </Stack>
  );
}

interface ClaudeCodeSetupProps {
  step: 'launch' | 'check';
  catalogName: string;
  modelSelector: string | null;
  catalogURL: string;
  hasInvokeAction: boolean;
  afterCheck?: React.ReactNode;
}

const catalogURLProblem = {
  'catalog-url': {
    title: 'The catalog URL does not match this Grafana selection',
    guidance: 'Go back, refresh catalogs, and select the catalog again.',
  },
  'insecure-url': {
    title: 'Use a secure Grafana URL',
    guidance: 'Open Grafana through its trusted HTTPS address. Plain HTTP is allowed only on loopback.',
  },
};

export function ClaudeCodeSetup({ step, hasInvokeAction, afterCheck, ...selection }: ClaudeCodeSetupProps) {
  const styles = useStyles2(getStyles);
  const problem = getClaudeSetupBlock(selection, config);
  if (problem === 'catalog-url' || problem === 'insecure-url') {
    const { title, guidance } = catalogURLProblem[problem];
    return (
      <Alert severity="warning" title={title}>
        {guidance}
      </Alert>
    );
  }
  if (step === 'check') {
    return problem ? null : (
      <ClaudeConnectionCheck
        catalogURL={selection.catalogURL}
        modelSelector={selection.modelSelector}
        afterCheck={hasInvokeAction ? afterCheck : undefined}
      />
    );
  }

  const cloudStyleNamespace = problem === 'stack-namespace';
  const command = problem ? null : claudeLaunchCommand(selection.catalogURL, selection.modelSelector);
  return (
    <div className={styles.panel}>
      {cloudStyleNamespace ? (
        <Alert severity="info" title="Launch instructions are not available for this stack namespace">
          This namespace uses Grafana Cloud&apos;s naming convention. Discovery doesn&apos;t tell us if this deployment
          can store and decrypt catalog keys. Ask your admin to confirm support.
        </Alert>
      ) : (
        <Text element="p">
          With Claude Code installed, use your approved credential workflow to load a Grafana service account token into{' '}
          <code>{grafanaTokenEnv}</code> in your terminal.
        </Text>
      )}
      <AccessRequest
        key={selection.catalogURL}
        request={claudeAccessRequest(config.namespace, selection.catalogName, selection.catalogURL)}
        hasInvokeAction={hasInvokeAction}
      />
      {problem === 'model-selector' && (
        <Alert severity="warning" title="Choose a different model ID or alias">
          Go back and choose a model ID or alias Claude Code can send unchanged, not a built-in choice like Sonnet.
        </Alert>
      )}
      {command && <ClaudeLaunch key={command} command={command} hasOverride={selection.modelSelector !== null} />}
    </div>
  );
}

function AccessRequest({ request, hasInvokeAction }: { request: string; hasInvokeAction: boolean }) {
  const styles = useStyles2(getStyles);
  return (
    <details className={styles.details}>
      <summary>Need a token?</summary>
      {!hasInvokeAction && (
        <p>Your signed-in account lacks the Messages action. Grafana checks your terminal token separately.</p>
      )}
      <p>Ask your admin for catalog access. The URL does not limit the token&apos;s permissions.</p>
      <CopyPreviewText label="Copy access request for your admin" text={request} />
      <p className={styles.request}>{request}</p>
    </details>
  );
}

function ClaudeLaunch({ command, hasOverride }: { command: string; hasOverride: boolean }) {
  const styles = useStyles2(getStyles);
  const commandDetails = useRef<HTMLDetailsElement>(null);
  return (
    <Stack direction="column" gap={1}>
      <Text element="h3" variant="h5">
        Paste in terminal
      </Text>
      <Text element="p">
        Paste in Bash or Zsh from a trusted directory. Only use a Claude Code profile and proxy that you trust with the
        token.
      </Text>
      <CopyPreviewText
        label="Copy Claude Code launch"
        text={command}
        primary
        onFailure={() => {
          if (commandDetails.current) {
            commandDetails.current.open = true;
          }
        }}
      />
      <details className={styles.details} ref={commandDetails}>
        <summary>Show command</summary>
        <pre className={styles.command} data-testid="claude-code-launch-command" tabIndex={0}>
          {command}
        </pre>
      </details>
      <details className={styles.details}>
        <summary>Before you paste</summary>
        <p>
          Check that the command targets your Grafana stack and saved catalog. Keep the token out of prompts, shell
          history, and settings files.
        </p>
        <p>
          {hasOverride
            ? 'The override sets the main model and Haiku default to your selection.'
            : 'The command leaves Claude Code’s model settings unchanged.'}{' '}
          It uses{' '}
          <TextLink
            href="https://code.claude.com/docs/en/whats-new/2026-w24#troubleshoot-with-safe-mode"
            external
            inline
          >
            safe mode (v2.1.169 or later)
          </TextLink>{' '}
          to skip local hooks; trusted managed settings can still apply. The catalog needs working stored provider keys.
          Discovery only lists models.
        </p>
      </details>
      <Text element="p" variant="bodySmall" color="secondary">
        Preview · Not verified with stock Claude Code.
      </Text>
    </Stack>
  );
}

function ClaudeConnectionCheck({
  catalogURL,
  modelSelector,
  afterCheck,
}: Pick<ClaudeCodeSetupProps, 'catalogURL' | 'modelSelector' | 'afterCheck'>) {
  const styles = useStyles2(getStyles);
  return (
    <div className={styles.panel}>
      <Text element="p">
        In the Claude Code session you just started, send <code>Reply with OK only. Do not use tools.</code>
      </Text>
      <Text element="p">
        An <code>OK</code> reply without an error is a basic check for this session. The prompt may incur charges.
      </Text>
      <details className={styles.details}>
        <summary>Troubleshoot, revoke access, or undo</summary>
        <p>
          Before sending a prompt, you can use <code>/status</code> to check that the base URL is{' '}
          <code>{catalogURL}</code> and the token source is <code>ANTHROPIC_AUTH_TOKEN</code>.{' '}
          {modelSelector !== null && (
            <>
              Check that the model matches your override, <code>{modelSelector}</code>.{' '}
            </>
          )}
          If anything differs or Claude asks you to sign in, exit and check your settings. Don&apos;t paste your token
          there.
        </p>
        <dl>
          <dt>401 — Token not accepted</dt>
          <dd>Check the token is loaded, valid for this stack, and not expired.</dd>
          <dt>403 — Access denied</dt>
          <dd>Ask your admin to check the terminal identity&apos;s catalog and Messages permissions.</dd>
          <dt>404 — Not found</dt>
          <dd>
            Check the Grafana subpath and catalog URL. If they&apos;re correct, the catalog may not serve Claude&apos;s
            model. Go Back or Change, open Override model, choose a catalog ID or alias, and copy and run the new
            command.
          </dd>
          <dt>424 — Dependency failed</dt>
          <dd>Ask your admin to check stored catalog keys and configuration.</dd>
        </dl>
        <p>
          Exit Claude Code to end this setup. Use <code>unset {grafanaTokenEnv}</code> to remove the local variable.
          Revoke or replace the token through its issuer, not by clearing the variable.
        </p>
        <TextLink href="https://code.claude.com/docs/en/llm-gateway-connect" external>
          Claude Code gateway settings reference
        </TextLink>
      </details>
      {afterCheck}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  panel: css({
    display: 'grid',
    gridTemplateColumns: 'minmax(0, 1fr)',
    gap: theme.spacing(2),
    overflowWrap: 'anywhere',
    '& > p': { margin: 0 },
  }),
  command: css({
    margin: theme.spacing(1, 0, 0),
    padding: theme.spacing(1.5),
    whiteSpace: 'pre',
    overflowX: 'auto',
    fontFamily: theme.typography.fontFamilyMonospace,
    fontSize: theme.typography.sm.fontSize,
    background: theme.colors.background.primary,
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
  }),
  request: css({ whiteSpace: 'pre-wrap' }),
  details: css({
    '& summary': { cursor: 'pointer', fontWeight: theme.typography.fontWeightMedium },
    '& > :not(summary)': { marginTop: theme.spacing(1) },
    '& dl': { margin: theme.spacing(1, 0) },
    '& dt': { fontWeight: theme.typography.fontWeightMedium },
    '& dd': { margin: theme.spacing(0, 0, 1) },
  }),
});
