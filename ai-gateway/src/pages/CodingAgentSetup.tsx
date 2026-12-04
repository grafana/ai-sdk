import React from 'react';
import { ClaudeCodeSetup } from './ClaudeCodeSetup';

export type CodingAgent = 'claude-code' | 'opencode' | 'pi' | 'codex';

export interface CodingAgentSetupProps {
  agent: CodingAgent;
  catalogName: string;
  modelSelector: string;
  catalogURL: string;
  hasInvokeAction: boolean;
  afterInstructions?: React.ReactNode;
}

export function CodingAgentSetup({ agent, ...selection }: CodingAgentSetupProps) {
  if (agent !== 'claude-code') {
    return null;
  }

  return <ClaudeCodeSetup {...selection} />;
}
