import React, { useState } from 'react';
import { Combobox, Field, Stack, Text } from '@grafana/ui';
import { ServedCatalogModel } from '../../api/modelCatalogs';
import { CodeSnippet } from '../CodeSnippet/CodeSnippet';
import { CAPTURE_HEADER, CaptureMode } from './captureMode';
import { GATEWAY_TOKEN_ENV, gatewayTokenExport } from './shell';

const PROVIDER = 'grafana-ai-gateway';

interface Props {
  catalogURL: string;
  models: ServedCatalogModel[];
  token: string;
  captureMode: CaptureMode | undefined;
}

function tomlString(value: string) {
  return JSON.stringify(value).replace(/\u007f/g, '\\u007f');
}

export function CodexSetup({ catalogURL, models, token, captureMode }: Props) {
  const [model, setModel] = useState(models[0].id);
  const settings = [
    `model = ${tomlString(model)}`,
    `model_provider = "${PROVIDER}"`,
    '',
    `[model_providers.${PROVIDER}]`,
    'name = "Grafana AI Gateway"',
    `base_url = ${tomlString(`${catalogURL}/v1`)}`,
    `env_key = "${GATEWAY_TOKEN_ENV}"`,
    'wire_api = "responses"',
  ];
  if (captureMode) {
    settings.push('', `[model_providers.${PROVIDER}.http_headers]`, `"${CAPTURE_HEADER}" = "${captureMode}"`);
    if (captureMode === 'gateway') {
      settings.push('"X-Grafana-Coding-Agent" = "codex"');
    }
  }

  return (
    <Stack direction="column" gap={1}>
      <CodexTokenExport token={token} />
      <Field label="Default model" noMargin>
        <Combobox
          aria-label="Default model"
          options={models.map(({ id, name }) => ({ value: id, label: name, description: id }))}
          value={model}
          onChange={({ value }) => setModel(value)}
        />
      </Field>
      <Text element="p">
        In <code>~/.codex/config.toml</code>, set <code>model</code> and <code>model_provider</code> before the first
        table, then add or replace the <code>{PROVIDER}</code> provider.
      </Text>
      <CodeSnippet code={settings.join('\n')} label="Codex configuration" wrap />
    </Stack>
  );
}

export function CodexTokenExport({ token }: { token: string }) {
  return (
    <>
      <Text element="p">
        Set this variable in the shell that starts Codex, or in your personal shell profile. Never commit the export.
      </Text>
      <CodeSnippet code={gatewayTokenExport(token)} label="Codex token export" wrap />
    </>
  );
}

export function StartCodex({ command, trustHooks }: { command: string; trustHooks: boolean }) {
  return (
    <Text element="p">
      Run <code>{command}</code>.
      {trustHooks && (
        <>
          {' '}
          On first setup, open <code>/hooks</code> in Codex and trust the agento11y hooks to record usage.
        </>
      )}
    </Text>
  );
}
