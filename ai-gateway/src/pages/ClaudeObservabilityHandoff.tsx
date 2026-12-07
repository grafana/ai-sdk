import React, { useId, useRef, useState } from 'react';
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
  modelSelector: string | null;
}) {
  const styles = useStyles2(getStyles);
  const [expanded, setExpanded] = useState(false);
  const disclosure = useRef<HTMLButtonElement>(null);
  const setup = useId();
  const href = expanded ? setupLink(config.appSubUrl) : null;
  const launch = expanded ? claudeLaunchCommand(catalogURL, modelSelector, 'existingCapture') : '';

  function skip() {
    setExpanded(false);
    disclosure.current?.focus();
  }

  return (
    <section aria-label="Agent Observability (optional)">
      <Stack direction="column" gap={1}>
        <Stack alignItems="center" gap={1} wrap="wrap">
          <Button
            ref={disclosure}
            className={styles.disclosure}
            icon={expanded ? 'angle-down' : 'angle-right'}
            variant="secondary"
            fill="text"
            size="sm"
            aria-controls={setup}
            aria-expanded={expanded}
            onClick={() => setExpanded((value) => !value)}
          >
            See tool calls and timing in Agent Observability
          </Button>
          <Badge text="Preview" color="blue" />
        </Stack>
        <div id={setup} hidden={!expanded}>
          {expanded && (
            <Box borderStyle="solid" borderColor="weak" borderRadius="default" padding={2}>
              <Stack direction="column" gap={1}>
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
                  You can check the Gateway connection without Agent Observability or any local capture tooling.
                </Text>
                <details>
                  <summary>Already configured</summary>
                  <Stack direction="column" gap={1}>
                    <Text element="p">
                      Use this only if the Agent Observability plugin is already enabled in your Claude user settings
                      and configured for this stack. No need to sign in again. If it sends elsewhere, keep that
                      destination and use the direct launch on the previous step.
                    </Text>
                    <Text element="p" color="secondary">
                      This launch is not safe mode. Run it only if you trust the directory, all enabled hooks, and
                      Claude&apos;s user and managed settings. Settings can override the Gateway endpoint. Hooks can run
                      at startup and read the Grafana token before you can check <code>/status</code>.
                    </Text>
                    <Text element="p" color="secondary">
                      This command sets the same catalog URL and credential variables as the direct launch. It applies
                      your model override only if you chose one. Use the terminal where you loaded your token. Before
                      prompting, use <code>/status</code> to check the Gateway URL, auth source (
                      <code>ANTHROPIC_AUTH_TOKEN</code>), and any model override. Exit if they don&apos;t match. This
                      preview doesn&apos;t verify capture or delivery.
                    </Text>
                    <pre className={styles.command} tabIndex={0}>
                      {launch}
                    </pre>
                    <CopyPreviewText label="Copy Claude launch with existing capture" text={launch} />
                  </Stack>
                </details>
                <details>
                  <summary>Capture settings and privacy</summary>
                  <Text element="p" color="secondary">
                    Agent Observability controls the destination, consent, optional tags, and its separate write
                    credential.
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
                <Stack alignItems="center" gap={1} wrap="wrap">
                  <Button variant="secondary" fill="text" size="sm" onClick={skip}>
                    Skip
                  </Button>
                  <Text variant="bodySmall" color="secondary">
                    Skipping doesn&apos;t disable any existing hooks.
                  </Text>
                </Stack>
              </Stack>
            </Box>
          )}
        </div>
      </Stack>
    </section>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  disclosure: css({
    '& > span': { whiteSpace: 'normal', textAlign: 'left' },
  }),
  command: css({
    margin: 0,
    padding: theme.spacing(1),
    overflowX: 'auto',
    whiteSpace: 'pre',
    background: theme.colors.background.secondary,
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
  }),
});
