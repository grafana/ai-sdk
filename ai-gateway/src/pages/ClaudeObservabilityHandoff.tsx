import React, { useId, useState } from 'react';
import { css } from '@emotion/css';
import { type GrafanaTheme2, textUtil } from '@grafana/data';
import { config } from '@grafana/runtime';
import { Badge, Box, Button, LinkButton, Stack, Text, TextLink, useStyles2 } from '@grafana/ui';
import { claudeLaunchCommand } from './claudeCodeRecipe';
import { CopyPreviewText } from './CopyPreviewText';

const SETUP_PATH = '/a/grafana-agento11y-app/setup-coding-agent';
const SETUP_DOCS =
  'https://grafana.com/docs/grafana-cloud/observe-and-act/agent-observability/get-started/instrument-coding-agents/';
const DISABLE_DOCS = 'https://code.claude.com/docs/en/plugins/cli-reference#plugin-disable';

function setupLink(subpath: string): string | null {
  if (subpath && (!subpath.startsWith('/') || subpath.startsWith('//'))) {
    return null;
  }
  try {
    const segments = subpath.split('/').map((segment) => decodeURIComponent(segment));
    if (segments.some((segment) => segment === '.' || segment === '..' || /[\\/?#%\p{Cc}]/u.test(segment))) {
      return null;
    }
    const path = `${subpath.replace(/\/+$/, '')}${SETUP_PATH}`;
    const origin = window.location.origin;
    const original = new URL(path, origin);
    const sanitized = new URL(textUtil.sanitizeUrl(path), origin);
    return original.origin === origin && sanitized.href === original.href ? path : null;
  } catch {
    return null;
  }
}

export function ClaudeObservabilityHandoff({
  catalogURL,
  modelSelector,
}: {
  catalogURL: string;
  modelSelector: string;
}) {
  const commandStyle = useStyles2(getCommandStyle);
  const [skipped, setSkipped] = useState(false);
  const heading = useId();
  const setup = useId();
  const href = setupLink(config.appSubUrl);
  const launch = claudeLaunchCommand(catalogURL, modelSelector, 'existingCapture');

  return (
    <Box
      element="section"
      aria-labelledby={heading}
      borderStyle="solid"
      borderColor="weak"
      borderRadius="default"
      padding={2}
    >
      <Stack direction="column" gap={1}>
        <Stack alignItems="center" gap={1} wrap="wrap">
          <Text element="h4" variant="h5" id={heading}>
            Agent Observability (optional)
          </Text>
          <Badge text="Preview" color="blue" />
          <Button
            variant="secondary"
            fill="text"
            size="sm"
            aria-controls={setup}
            aria-expanded={!skipped}
            onClick={() => setSkipped((value) => !value)}
          >
            {skipped ? 'Show Agent Observability setup' : 'Skip'}
          </Button>
        </Stack>
        <div id={setup} hidden={skipped}>
          <Stack direction="column" gap={1}>
            <Text element="p">See which tools Claude runs locally and how long they take.</Text>
            <Text element="p" color="secondary">
              For capture on this Grafana stack, we recommend metadata-only: model and token usage, tool names, and
              timing without prompt, response, or tool payloads in session exports. Enabled guards can send content
              separately.
            </Text>
            {href && (
              <div>
                <LinkButton
                  href={href}
                  target="_blank"
                  rel="noopener noreferrer"
                  icon="external-link-alt"
                  variant="secondary"
                  size="sm"
                >
                  Open Agent Observability setup
                </LinkButton>
              </div>
            )}
            <Text element="p" color="secondary" variant="bodySmall">
              The direct Claude instructions above work without local capture tooling, even if Agent Observability
              isn&apos;t available on this stack.
            </Text>
            <details>
              <summary>Already configured</summary>
              <Stack direction="column" gap={1}>
                <Text element="p">
                  Use this only if the Agent Observability plugin is already enabled in your Claude user settings and
                  configured for this stack. No need to sign in again. If it sends elsewhere, keep that destination and
                  use the direct instructions above.
                </Text>
                <Text element="p" color="secondary">
                  This launch is not safe mode. Run it only if you trust the directory, all enabled hooks, and
                  Claude&apos;s user and managed settings. Settings can override the Gateway endpoint. Hooks can run at
                  startup and read the Grafana token before you can check <code>/status</code>.
                </Text>
                <Text element="p" color="secondary">
                  The block sets the same catalog, model, and credential variables as the direct launch. Paste it where
                  you loaded your token. Before sending a prompt, repeat the <code>/status</code> checks above and exit
                  if anything differs. This preview doesn&apos;t verify capture or delivery.
                </Text>
                <pre className={commandStyle}>{launch}</pre>
                <CopyPreviewText label="Copy Claude launch with existing capture" text={launch} />
              </Stack>
            </details>
            <details>
              <summary>Capture settings and privacy</summary>
              <Text element="p" color="secondary">
                Agent Observability controls the destination, consent, optional tags, and its separate write credential.
              </Text>
            </details>
            <Stack gap={2} wrap="wrap">
              <TextLink href={SETUP_DOCS} external variant="bodySmall" referrerPolicy="no-referrer">
                Setup and capture settings
              </TextLink>
              <TextLink href={DISABLE_DOCS} external variant="bodySmall" referrerPolicy="no-referrer">
                Disable the Claude capture plugin
              </TextLink>
            </Stack>
          </Stack>
        </div>
        {skipped && (
          <Text element="p" color="secondary" variant="bodySmall">
            Continue with the direct Claude instructions above. Skipping doesn&apos;t disable any existing hooks.
          </Text>
        )}
      </Stack>
    </Box>
  );
}

const getCommandStyle = (theme: GrafanaTheme2) =>
  css({
    margin: 0,
    padding: theme.spacing(1),
    overflowX: 'auto',
    whiteSpace: 'pre',
    background: theme.colors.background.secondary,
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
  });
