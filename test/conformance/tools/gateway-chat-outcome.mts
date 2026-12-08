export interface Warning {
  type: string;
  feature: string;
}

export interface ChatIdentity {
  id: string;
  model: string;
  created: number;
  warnings?: Warning[];
}

export interface ChatTool {
  id: string;
  name: string;
  arguments: string;
}

export interface ChatTurn extends Partial<ChatIdentity> {
  text?: string;
  finishes?: string[];
  usage?: number[];
  lastEmptyChoiceUsage?: number;
  choices?: number;
  tools?: ChatTool[];
  fragments?: string[];
  chunks?: ChatIdentity[];
  status?: number;
  error?: string;
  iterationError?: boolean;
  done?: boolean;
  parsed?: unknown;
  private?: boolean;
}

export interface ProtocolCapture {
  completed: boolean;
  error?: string;
  turns: ChatTurn[];
}

export const tokenLimitScenario = "chat-token-limit-fallback";
export const tokenLimits = [["max_tokens", 17], ["max_completion_tokens", 29]] as const;

export const schema = { type: "object", properties: { answer: { type: "string" } }, required: ["answer"], additionalProperties: false } as const;
