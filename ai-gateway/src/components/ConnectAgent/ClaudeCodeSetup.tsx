import React, { useId, useState } from 'react';
import { css } from '@emotion/css';
import { GrafanaTheme2 } from '@grafana/data';
import { Button, Stack, TabContent, Text, TextLink, useStyles2 } from '@grafana/ui';
import { LINKS } from '../../pages/overview/content';
import { CodeSnippet } from '../CodeSnippet/CodeSnippet';
import { claudeCodeSnippets } from './claudeCode';
import { CaptureMode } from './captureMode';

interface Props {
  catalog: string;
  catalogURL: string;
  token: string;
  credentialLabel: 'key' | 'token';
  captureMode: CaptureMode | undefined;
}

const TABS = ['Environment variables', 'Settings file'];

export function ClaudeCodeSetup({ catalog, catalogURL, token, credentialLabel, captureMode }: Props) {
  const styles = useStyles2(getStyles);
  const [activeTab, setActiveTab] = useState(0);
  const id = useId();
  const { shell, settings } = claudeCodeSnippets(catalogURL, token, captureMode);

  function onTabKey(event: React.KeyboardEvent) {
    let next = activeTab;
    switch (event.key) {
      case 'ArrowLeft':
        next = (activeTab + TABS.length - 1) % TABS.length;
        break;
      case 'ArrowRight':
        next = (activeTab + 1) % TABS.length;
        break;
      case 'Home':
        next = 0;
        break;
      case 'End':
        next = TABS.length - 1;
        break;
      default:
        return;
    }
    event.preventDefault();
    setActiveTab(next);
    document.getElementById(`${id}-tab-${next}`)?.focus();
  }

  return (
    <>
      <Text element="p" color="secondary">
        Claude Code will use the models and provider {credentialLabel === 'token' ? 'credentials' : 'keys'} in the{' '}
        {catalog} catalog.
      </Text>
      <div className={styles.tabs} role="tablist" aria-label="Configuration method" onKeyDown={onTabKey}>
        {TABS.map((label, index) => (
          <Button
            key={label}
            id={`${id}-tab-${index}`}
            role="tab"
            variant="secondary"
            fill="text"
            aria-selected={index === activeTab}
            aria-controls={id}
            tabIndex={index === activeTab ? 0 : -1}
            onClick={() => setActiveTab(index)}
          >
            {label}
          </Button>
        ))}
      </div>
      <TabContent id={id} role="tabpanel" aria-labelledby={`${id}-tab-${activeTab}`}>
        <Stack direction="column" gap={1}>
          {activeTab === 1 ? (
            <>
              <Text element="p">
                Merge these entries into <code>env</code> in <code>~/.claude/settings.json</code>. Keep your other
                settings.
              </Text>
              <CodeSnippet code={settings} label="settings" wrap />
              <Text element="p" color="secondary">
                To undo, remove these entries from <code>env</code>.
              </Text>
            </>
          ) : (
            <>
              <Text element="p">
                Add these lines to your shell profile, such as <code>~/.zshrc</code> or <code>~/.bashrc</code>.
              </Text>
              <CodeSnippet code={shell} label="environment variables" wrap />
              <Text element="p" color="secondary">
                To undo, remove the lines and open a new terminal.
              </Text>
            </>
          )}
          {captureMode && (
            <Text element="p" color="secondary">
              If you already set <code>ANTHROPIC_CUSTOM_HEADERS</code>, keep your other headers and replace the capture
              header rather than adding a second one.
            </Text>
          )}
          <Text element="p" color="secondary">
            Never put your {credentialLabel} in a project&apos;s <code>.claude/settings.json</code>.
          </Text>
        </Stack>
      </TabContent>
    </>
  );
}

export function StartClaudeCode({ command }: { command: string }) {
  return (
    <>
      <Text element="p">
        In a new terminal, run <code>{command}</code>. Check that <code>/status</code> shows your catalog as the
        Anthropic base URL. Run <code>/model</code> to choose a model from your catalog, then send a prompt.
      </Text>
      <details>
        <summary>Troubleshooting</summary>
        <ul>
          <li>
            <strong>401:</strong> Check the token and make sure <code>ANTHROPIC_API_KEY</code> is empty.
          </li>
          <li>
            <strong>403:</strong> Check that the service account can invoke model catalogs and access the Gateway.
            Remove any configured <code>apiKeyHelper</code>; Grafana rejects the <code>x-api-key</code> header it adds.
          </li>
          <li>
            <strong>Unknown model:</strong> Pick a model with <code>/model</code>. If it isn&apos;t listed, see{' '}
            <TextLink href={LINKS.claudeModelSelection} external>
              how to select a model manually
            </TextLink>
            .
          </li>
        </ul>
      </details>
    </>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  tabs: css({
    display: 'flex',
    flexWrap: 'wrap',
    borderBottom: `1px solid ${theme.colors.border.weak}`,
    '& [role="tab"]': { borderBottom: '2px solid transparent' },
    '& [aria-selected="true"]': { borderBottomColor: theme.colors.primary.main },
  }),
});
