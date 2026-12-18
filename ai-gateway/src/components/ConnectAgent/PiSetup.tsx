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

export function PiSetup({ catalogURL, models, token, captureMode }: Props) {
  const settings = JSON.stringify(
    {
      providers: {
        'grafana-ai-gateway': {
          baseUrl: `${catalogURL}/v1`,
          api: 'openai-completions',
          apiKey: `$${GATEWAY_TOKEN_ENV}`,
          ...(captureMode && {
            headers: {
              [CAPTURE_HEADER]: captureMode,
              ...(captureMode === 'gateway' && { 'X-Grafana-Coding-Agent': 'pi' }),
            },
          }),
          ...(captureMode === 'gateway' && {
            compat: { sendSessionAffinityHeaders: true, sessionAffinityFormat: 'openai-nosession' },
          }),
          models,
        },
      },
    },
    null,
    2
  );

  return (
    <Stack direction="column" gap={1}>
      <PiTokenExport token={token} />
      <Text element="p">
        Merge this provider into <code>~/.pi/agent/models.json</code>. Replace just this provider if it already exists.
      </Text>
      <CodeSnippet code={settings} label="Pi configuration" wrap />
    </Stack>
  );
}

export function PiTokenExport({ token }: { token: string }) {
  return (
    <>
      <Text element="p">
        Set this variable in the shell that starts Pi, or in your personal shell profile. Never commit the export.
      </Text>
      <CodeSnippet code={gatewayTokenExport(token)} label="Pi token export" wrap />
    </>
  );
}

export function StartPi({ command }: { command: string }) {
  return (
    <Text element="p">
      Run <code>{command}</code>, then choose a model from <code>grafana-ai-gateway</code> with <code>/model</code>.
    </Text>
  );
}
