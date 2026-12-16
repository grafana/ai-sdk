import { rowResult, type Identity, type Result } from "./gateway-conformance-report.mts";
import { runMatrix } from "./gateway-matrix.mts";
import { codexRows } from "./gateway-agent-codex.mts";
import { openCodeReadRow } from "./gateway-agent-opencode.mts";
import { piReadRow } from "./gateway-agent-pi.mts";

export type AgentRow = Identity & { lane: "agent" };

export function agentInventory(): AgentRow[] {
  return [piReadRow, openCodeReadRow, ...codexRows];
}

export function reportAgentPrerequisites(rows: AgentRow[], signal: AbortSignal, record: (row: Result) => void) {
  return runMatrix(rows, {
    signal,
    stage: "prerequisite",
    unavailable: () => "verified stock client, runtime, and confined launcher are not available",
    attempt: async () => { throw new Error("agent launch unavailable"); },
    record: row => record(rowResult(row, row)),
  });
}
