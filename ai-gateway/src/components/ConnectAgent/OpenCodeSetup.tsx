import React from 'react';
import { Stack, Text } from '@grafana/ui';
import { ServedCatalogModel } from '../../api/modelCatalogs';
import { CodeSnippet } from '../CodeSnippet/CodeSnippet';
import { GATEWAY_TOKEN_ENV, gatewayTokenExport } from './shell';
import { CAPTURE_HEADER, CaptureMode } from './captureMode';

interface Props {
  catalogURL: string;
  models: ServedCatalogModel[];
  token: string;
  captureMode: CaptureMode | undefined;
}

export function OpenCodeSetup({ catalogURL, models, token, captureMode }: Props) {
  const settings = JSON.stringify(
    {
      $schema: 'https://opencode.ai/config.json',
      providers: {
        'grafana-ai-gateway': {
          name: 'Grafana AI Gateway',
          package: '@opencode/ai/providers/openai-compatible',
          settings: {
            baseURL: `${catalogURL}/v1`,
            apiKey: null,
            ...(captureMode && { headers: { [CAPTURE_HEADER]: captureMode } }),
          },
          models: Object.fromEntries(models.map(({ id, name }) => [id, { name }])),
        },
      },
    },
    null,
    2
  )
    .replace(/\{(?=(env|file):)/g, '\\u007b')
    .replace('"apiKey": null', `"apiKey": "{env:${GATEWAY_TOKEN_ENV}}"`);

  return (
    <Stack direction="column" gap={1}>
      <Text element="p">
        Add this export to your personal shell profile, then open a new terminal. Never commit the export.
      </Text>
      <CodeSnippet code={gatewayTokenExport(token)} label="OpenCode token export" wrap />
      <Text element="p">
        Merge this provider into <code>~/.config/opencode/opencode.json</code>. If it already exists, replace that
        provider and keep your other settings.
      </Text>
      <CodeSnippet code={settings} label="OpenCode configuration" wrap />
    </Stack>
  );
}
