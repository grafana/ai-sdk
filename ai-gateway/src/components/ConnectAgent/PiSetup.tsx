import React from 'react';
import { Stack, Text } from '@grafana/ui';
import { CodeSnippet } from '../CodeSnippet/CodeSnippet';
import { CatalogSelection } from './CatalogPicker';
import { GATEWAY_TOKEN_ENV, gatewayTokenExport } from './shell';

interface Props {
  catalogURL: string;
  models: CatalogSelection['models'];
  token: string;
}

export function PiSetup({ catalogURL, models, token }: Props) {
  const settings = JSON.stringify(
    {
      providers: {
        'grafana-ai-gateway': {
          baseUrl: `${catalogURL}/v1`,
          api: 'openai-completions',
          apiKey: `$${GATEWAY_TOKEN_ENV}`,
          models,
        },
      },
    },
    null,
    2
  );

  return (
    <Stack direction="column" gap={1}>
      <Text element="p">
        Set this variable in the shell that starts Pi, or in your personal shell profile. Never commit the export.
      </Text>
      <CodeSnippet code={gatewayTokenExport(token)} label="Pi token export" wrap />
      <Text element="p">
        Merge this provider into <code>~/.pi/agent/models.json</code>. Replace just this provider if it already exists.
      </Text>
      <CodeSnippet code={settings} label="Pi configuration" wrap />
    </Stack>
  );
}

export function StartPi() {
  return (
    <Text element="p">
      Run <code>pi</code>, then choose a model from <code>grafana-ai-gateway</code> with <code>/model</code>.
    </Text>
  );
}
