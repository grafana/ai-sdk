import React from 'react';
import { Alert } from '@grafana/ui';

export type CodingAgent = 'claude-code' | 'opencode' | 'pi' | 'codex';
export type CodingAgentSetupStep = 'launch' | 'check';

export interface CodingAgentSetupProps {
  agent: CodingAgent;
  catalogName: string;
  modelSelector: string | null;
  catalogURL: string;
  hasInvokeAction: boolean;
  step: CodingAgentSetupStep;
}

export function canCheckCodingAgentSetup(
  _selection: Pick<CodingAgentSetupProps, 'agent' | 'catalogName' | 'modelSelector' | 'catalogURL'>
): boolean {
  return false;
}

export function CodingAgentSetup({ agent, step }: CodingAgentSetupProps) {
  if (agent !== 'claude-code') {
    return null;
  }

  return (
    <Alert
      severity="info"
      title={
        step === 'launch'
          ? 'Launch instructions are not available here yet'
          : 'Verification instructions are not available here yet'
      }
    >
      No terminal setup or verification has run.
    </Alert>
  );
}
