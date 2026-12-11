import React, { useEffect, useState } from 'react';
import { config, getPluginSettings } from '@grafana/runtime';
import { Alert, RadioButtonGroup, Stack, Text, TextLink } from '@grafana/ui';
import { CaptureMode } from './captureMode';

const AGENTO11Y_APP = 'grafana-agento11y-app';
const AGENTO11Y_INSTALL = 'https://github.com/grafana/agento11y/tree/main/plugins/agento11y#install';
const AVAILABILITY_TIMEOUT_MS = 5000;
const OPTIONS: Array<{ label: string; value: CaptureMode }> = [
  { label: 'Gateway records', value: 'gateway' },
  { label: 'agento11y CLI', value: 'cli' },
];

export function useUsageTrackingAvailability() {
  const isCloud = /^stacks-[1-9]\d*$/.test(config.namespace);
  const [enabled, setEnabled] = useState<boolean>();

  useEffect(() => {
    if (!isCloud) {
      return;
    }
    let pending = true;
    const timeout = window.setTimeout(() => finish(false), AVAILABILITY_TIMEOUT_MS);
    function finish(available: boolean) {
      if (pending) {
        pending = false;
        window.clearTimeout(timeout);
        setEnabled(available);
      }
    }
    getPluginSettings(AGENTO11Y_APP).then(
      (settings) => finish(settings.enabled === true),
      () => finish(false)
    );
    return () => {
      pending = false;
      window.clearTimeout(timeout);
    };
  }, [isCloud]);

  return isCloud ? enabled : false;
}

interface Props {
  mode: CaptureMode;
  onChange: (mode: CaptureMode) => void;
  canUseCLI: boolean;
  catalogAllowsCLI: boolean;
}

export function UsageTracking({ mode, onChange, canUseCLI, catalogAllowsCLI }: Props) {
  return (
    <Stack direction="column" gap={1} alignItems="flex-start">
      <Text element="h3" variant="h6">
        Usage tracking
      </Text>
      {canUseCLI ? (
        <RadioButtonGroup aria-label="Usage tracking" options={OPTIONS} value={mode} onChange={onChange} />
      ) : (
        <Text element="p">
          {catalogAllowsCLI ? 'Gateway records usage for this agent.' : 'This catalog requires Gateway recording.'}
        </Text>
      )}
      {mode === 'cli' ? (
        <Text element="p" color="secondary">
          The agento11y CLI records usage while your agent still sends model requests through the Gateway.
        </Text>
      ) : (
        <>
          <Text element="p" color="secondary">
            The Gateway records usage in Agent Observability. No installation is needed.
          </Text>
          <Alert severity="warning" title="Avoid recording usage twice" topSpacing={0} bottomSpacing={0}>
            If you already installed agento11y capture for this agent, disable it before starting the agent.
          </Alert>
        </>
      )}
      {canUseCLI && (
        <Text element="p" color="secondary">
          To switch modes, stop the agent, replace the previous configuration, and start the agent again. Keep the same
          key.
        </Text>
      )}
    </Stack>
  );
}

export function CLIRecordingSetup() {
  return (
    <Text element="p">
      If you haven&apos;t connected the CLI to this stack,{' '}
      <TextLink href={AGENTO11Y_INSTALL} external>
        install the agento11y CLI
      </TextLink>{' '}
      if needed, then run <code>agento11y login</code> and choose Grafana Cloud. When login asks for your connection
      details, open{' '}
      <TextLink href={`${config.appSubUrl}/a/${AGENTO11Y_APP}/setup-coding-agent`} external>
        Agent Observability setup
      </TextLink>{' '}
      in this stack and paste its connection block into your terminal.
    </Text>
  );
}
