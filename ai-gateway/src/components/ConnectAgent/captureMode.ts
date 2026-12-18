export type CaptureMode = 'gateway' | 'cli';

export const CAPTURE_HEADER = 'X-Grafana-Coding-Agent-Capture';

export const CLI_SUPPORTED_AGENTS = new Set(['claude', 'opencode', 'pi', 'codex']);
