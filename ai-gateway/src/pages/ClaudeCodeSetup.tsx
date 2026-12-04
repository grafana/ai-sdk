import React, { useState } from 'react';
import { css } from '@emotion/css';
import type { GrafanaTheme2 } from '@grafana/data';
import { config } from '@grafana/runtime';
import { Alert, Button, Stack, Text, TextLink, useStyles2 } from '@grafana/ui';
import { catalogBaseURL, gatewayEndpoint } from '../constants';
import {
  claudeAccessRequest,
  claudeLaunchCommand,
  grafanaTokenEnv,
  isLiteralClaudeModel,
  isSafeCatalogURL,
} from './claudeCodeRecipe';

function CopyPreviewText({ label, text }: { label: string; text: string }) {
  const [status, setStatus] = useState<'copying' | 'copied' | 'failed'>();

  async function copy() {
    setStatus('copying');
    try {
      if (!window.isSecureContext || !navigator.clipboard?.writeText) {
        setStatus('failed');
        return;
      }
      await navigator.clipboard.writeText(text);
      setStatus('copied');
    } catch {
      setStatus('failed');
    }
  }

  return (
    <Stack alignItems="center" gap={1} wrap="wrap">
      <Button icon="copy" variant="secondary" size="sm" onClick={copy} disabled={status === 'copying'}>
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
  catalogName: string;
  modelSelector: string;
  catalogURL: string;
  hasInvokeAction: boolean;
  afterInstructions?: React.ReactNode;
}

export function ClaudeCodeSetup({
  catalogName,
  modelSelector,
  catalogURL,
  hasInvokeAction,
  afterInstructions,
}: ClaudeCodeSetupProps) {
  const styles = useStyles2(getStyles);
  const { appUrl, namespace } = config;
  if (catalogURL !== catalogBaseURL(gatewayEndpoint(appUrl, namespace), catalogName)) {
    return (
      <Alert severity="warning" title="The catalog URL does not match this Grafana selection">
        Refresh catalogs and select the catalog again before configuring Claude Code.
      </Alert>
    );
  }
  if (!isSafeCatalogURL(catalogURL)) {
    return (
      <Alert severity="warning" title="Use a secure Grafana URL">
        Open Grafana through its trusted HTTPS address before configuring Claude Code. Plain HTTP is only allowed on
        your own machine (loopback).
      </Alert>
    );
  }

  const cloudStyleNamespace = /^stacks-\d+$/.test(namespace);
  const launch =
    !cloudStyleNamespace && isLiteralClaudeModel(modelSelector) ? claudeLaunchCommand(catalogURL, modelSelector) : null;
  const accessRequest = claudeAccessRequest(namespace, catalogName, catalogURL);
  return (
    <div className={styles.panel}>
      {cloudStyleNamespace ? (
        <Alert severity="info" title="Launch instructions are not available for this stack namespace">
          This namespace uses Grafana Cloud&apos;s naming convention. Discovery does not tell us if this deployment can
          store and decrypt catalog keys. Ask your admin to confirm support for stored catalog keys.
        </Alert>
      ) : (
        <Stack direction="column" gap={1}>
          <Text element="p" variant="bodySmall" color="secondary">
            Preview: stock Claude Code has not been verified with this setup. The catalog needs working stored provider
            credentials; discovery only lists models.
          </Text>
          <Text element="h4" variant="h5">
            1. Use your Grafana credential
          </Text>
          <Text element="p">
            Set <code>{grafanaTokenEnv}</code> in your local Bash or Zsh terminal using your approved secret manager or
            credential workflow. Use a Grafana service account token approved for this catalog, not an Anthropic key.
            Don&apos;t put the token in this page, a prompt, shell history, or a settings file.
          </Text>
          {!hasInvokeAction && (
            <Text element="p" color="secondary">
              Your signed-in Grafana account lacks the Messages action. Your terminal token is checked separately.
            </Text>
          )}
        </Stack>
      )}
      <Stack direction="column" gap={1}>
        <CopyPreviewText key={accessRequest} label="Copy access request for your admin" text={accessRequest} />
        <Text element="p" variant="bodySmall" color="secondary">
          The request includes the catalog and the minimum permissions, not a token. The catalog URL does not limit what
          a token can access.
        </Text>
        <details className={styles.details}>
          <summary>View access request</summary>
          <p className={styles.request}>{accessRequest}</p>
        </details>
      </Stack>
      {!cloudStyleNamespace && !launch && (
        <Alert severity="warning" title="Choose a different model ID or alias">
          Choose a selector that Claude Code can send unchanged to the catalog, not a built-in choice such as Sonnet or
          Opus.
        </Alert>
      )}
      {launch && (
        <>
          <Stack direction="column" gap={1}>
            <Text element="h4" variant="h5">
              2. Launch Claude Code
            </Text>
            <Text element="p">
              Use an existing Claude Code installation that supports <code>--safe-mode</code> (introduced in{' '}
              <TextLink
                href="https://code.claude.com/docs/en/whats-new/2026-w24#troubleshoot-with-safe-mode"
                external
                inline
              >
                v2.1.169
              </TextLink>
              ). In the same terminal, change to a trusted empty directory. Confirm the snippet points to your Grafana
              stack and saved catalog before pasting it into Bash or Zsh. It uses your selection for both the main and
              background model. Safe mode skips local hooks, but managed settings can still apply. Don&apos;t use a
              profile that routes the bearer to a different endpoint or through an untrusted proxy.
            </Text>
            <pre className={styles.command} data-testid="claude-code-launch-command">
              {launch}
            </pre>
            <CopyPreviewText key={launch} label="Copy Claude Code launch" text={launch} />
          </Stack>
          <Stack direction="column" gap={1}>
            <Text element="h4" variant="h5">
              3. Check the connection in Claude Code
            </Text>
            <Text element="p">
              Run <code>/status</code>. Confirm the base URL and model match your selection, and that the auth token
              source is <code>ANTHROPIC_AUTH_TOKEN</code>. If Claude Code asks you to sign in or the settings differ,
              exit and check your local or managed configuration. Don&apos;t enter the Grafana token there.
            </Text>
            <Text element="p">
              Close the status view and send <code>Reply with OK only. Do not use tools.</code> This sends a real model
              request and may incur charges. An OK reply without an error is a basic inference check for this session,
              not proof of background calls, tool continuation, or which provider served it.
            </Text>
          </Stack>
          <details className={styles.details}>
            <summary>Troubleshoot, revoke access, or undo</summary>
            <dl>
              <dt>401 — Token not accepted</dt>
              <dd>Check that your approved token is present, valid for this Grafana stack, and has not expired.</dd>
              <dt>403 — Access denied</dt>
              <dd>
                Ask your admin to check the terminal identity&apos;s catalog and Messages permissions on this stack.
              </dd>
              <dt>404 — Not found</dt>
              <dd>
                Check the Grafana subpath, catalog URL and model selector. Refresh the picker if a catalog or model was
                removed.
              </dd>
              <dt>424 — Dependency failed</dt>
              <dd>Ask the catalog admin to check the saved catalog configuration and stored provider keys.</dd>
            </dl>
            <Text element="p">
              Exit Claude Code to end the temporary setup. Close the terminal or run{' '}
              <code>unset {grafanaTokenEnv}</code> to clear the local variable. This doesn&apos;t revoke the token.
              Revoke it in Grafana or ask the issuer to revoke it. If it expires, get a replacement through your
              approved credential workflow.
            </Text>
            <TextLink href="https://code.claude.com/docs/en/llm-gateway-connect" external>
              Claude Code gateway settings reference
            </TextLink>
          </details>
          {afterInstructions}
        </>
      )}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  panel: css({
    display: 'grid',
    gridTemplateColumns: 'minmax(0, 1fr)',
    gap: theme.spacing(2),
    overflowWrap: 'anywhere',
  }),
  command: css({
    margin: 0,
    padding: theme.spacing(1.5),
    whiteSpace: 'pre',
    overflowX: 'auto',
    fontFamily: theme.typography.fontFamilyMonospace,
    fontSize: theme.typography.sm.fontSize,
    background: theme.colors.background.primary,
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
  }),
  request: css({ margin: theme.spacing(1, 0, 0), whiteSpace: 'pre-wrap' }),
  details: css({
    '& summary': { cursor: 'pointer', fontWeight: theme.typography.fontWeightMedium },
    '& dl': { margin: theme.spacing(1, 0) },
    '& dt': { fontWeight: theme.typography.fontWeightMedium },
    '& dd': { margin: theme.spacing(0, 0, 1) },
  }),
});
