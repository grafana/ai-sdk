import React, { useId, useState } from 'react';
import { Stack, Tab, TabContent, TabsBar, Text } from '@grafana/ui';
import { CodeSnippet } from '../CodeSnippet/CodeSnippet';
import { claudeCodeSnippets } from './claudeCode';

interface Props {
  catalog: string;
  catalogURL: string;
  token: string;
}

export function ClaudeCodeSetup({ catalog, catalogURL, token }: Props) {
  const [settingsFile, setSettingsFile] = useState(false);
  const id = useId();
  const { shell, settings } = claudeCodeSnippets(catalogURL, token);

  return (
    <>
      <Text element="p" color="secondary">
        Claude Code will use the models and provider keys in the {catalog} catalog.
      </Text>
      <TabsBar aria-label="Configuration method">
        <Tab
          id={`${id}-shell`}
          aria-controls={id}
          label="Environment variables"
          active={!settingsFile}
          onChangeTab={() => setSettingsFile(false)}
        />
        <Tab
          id={`${id}-settings`}
          aria-controls={id}
          label="Settings file"
          active={settingsFile}
          onChangeTab={() => setSettingsFile(true)}
        />
      </TabsBar>
      <TabContent id={id} aria-labelledby={`${id}-${settingsFile ? 'settings' : 'shell'}`}>
        <Stack direction="column" gap={1}>
          {settingsFile ? (
            <>
              <Text element="p">
                Merge these entries into <code>env</code> in <code>~/.claude/settings.json</code>. Keep your other
                settings.
              </Text>
              <CodeSnippet code={settings} label="settings" wrap />
              <Text element="p" color="secondary">
                To undo, remove these four entries from <code>env</code>.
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
          <Text element="p" color="secondary">
            Never put your key in a project&apos;s <code>.claude/settings.json</code>.
          </Text>
        </Stack>
      </TabContent>
    </>
  );
}

export function StartClaudeCode() {
  return (
    <>
      <Text element="p">
        In a new terminal, run <code>claude</code>. Check that <code>/status</code> shows your catalog as the Anthropic
        base URL, then send a prompt.
      </Text>
      <details>
        <summary>Troubleshooting</summary>
        <ul>
          <li>
            <strong>401:</strong> Check the token and make sure <code>ANTHROPIC_API_KEY</code> is empty.
          </li>
          <li>
            <strong>403:</strong> Make sure the service account can invoke model catalogs and access the Gateway.
          </li>
          <li>
            <strong>Unknown model:</strong> Pick a model with <code>/model</code>. The picker only shows IDs containing{' '}
            <code>claude</code> or <code>anthropic</code>.
          </li>
        </ul>
      </details>
    </>
  );
}
