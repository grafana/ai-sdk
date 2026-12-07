import React from 'react';
import { config } from '@grafana/runtime';
import { ClaudeCodeSetup } from './ClaudeCodeSetup';
import { getClaudeSetupBlock } from './claudeCodeRecipe';

export type CodingAgent = 'claude-code' | 'opencode' | 'pi' | 'codex';
export type CodingAgentSetupStep = 'launch' | 'check';

export interface CodingAgentSetupProps {
  agent: CodingAgent;
  catalogName: string;
  modelSelector: string | null;
  catalogURL: string;
  hasInvokeAction: boolean;
  step: CodingAgentSetupStep;
  afterCheck?: React.ReactNode;
}

export function canCheckCodingAgentSetup(
  selection: Pick<CodingAgentSetupProps, 'agent' | 'catalogName' | 'modelSelector' | 'catalogURL'>
): boolean {
  return selection.agent === 'claude-code' && getClaudeSetupBlock(selection, config) === undefined;
}

export function CodingAgentSetup({ agent, ...selection }: CodingAgentSetupProps) {
  if (agent !== 'claude-code') {
    return null;
  }

  return <ClaudeCodeSetup {...selection} />;
}
