import React from 'react';
import { Alert } from '@grafana/ui';

export type CodingAgent = 'claude-code' | 'opencode' | 'pi' | 'codex';

export interface CodingAgentSetupProps {
  agent: CodingAgent;
  catalogName: string;
  modelSelector: string;
  catalogURL: string;
  hasInvokeAction: boolean;
}

export function CodingAgentSetup({ agent }: CodingAgentSetupProps) {
  if (agent !== 'claude-code') {
    return null;
  }

  return (
    <Alert severity="info" title="Claude Code setup is not available here yet">
      This catalog and model are selected, but no terminal setup or verification has run.
    </Alert>
  );
}
