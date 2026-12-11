import React, { useEffect, useState } from 'react';
import { config, getPluginSettings } from '@grafana/runtime';
import { Alert, RadioButtonGroup, Stack, Text, TextLink } from '@grafana/ui';
import { CaptureMode } from './captureMode';

const AGENTO11Y_APP = 'grafana-agento11y-app';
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
    let active = true;
    getPluginSettings(AGENTO11Y_APP).then(
      (settings) => {
        if (active) {
          setEnabled(settings.enabled === true);
        }
      },
      () => {
        if (active) {
          setEnabled(false);
        }
      }
    );
    return () => {
      active = false;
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
      <TextLink href={`${config.appSubUrl}/a/${AGENTO11Y_APP}/setup-coding-agent`}>
        Set up the agento11y CLI
      </TextLink>{' '}
      in this Grafana stack. Run <code>agento11y login</code> unless you already configured it for this stack.
    </Text>
  );
}
