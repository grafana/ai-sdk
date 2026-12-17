import { reconcile, type Execution } from "./gateway-matrix.mts";

export interface Identity {
  id: string;
  lane: "providerwire" | "inbound";
  scenario: string;
  client: string;
  clientVersion: string;
  inboundAPI: string;
  nativeBackend: string;
  host: "grafana-container" | "platform-test-host";
  source: "upstream" | "recorded" | "synthetic";
  expectedFailures?: { name: string; issues: number[] }[];
}

export interface Result extends Identity {
  selector: string;
  outcome: "passed" | "failed" | "not-executed";
  invoked: boolean;
  failedStage: string | null;
  errors: string[];
  artifact?: string;
}

export type Selection = Partial<Pick<Identity, "id" | "lane" | "scenario" | "client" | "nativeBackend">>;

export function selectRows<T extends Identity>(rows: T[], filter: Selection) {
  const selected = rows.filter(row => Object.entries(filter).every(([key, value]) => row[key as keyof Selection] === value));
  if (!selected.length) throw new Error("no rows matched the Gateway inventory");
  return selected;
}

export function selector(row: Identity) {
  return `--row ${row.id}`;
}

export function rowResult(identity: Identity, execution: Execution<string>) {
  const { outcome, invoked, stage, errors, artifact } = execution;
  const result: Result = { ...identityOnly(identity), selector: selector(identity), outcome, invoked,
    failedStage: outcome === "passed" ? null : stage, errors };
  if (artifact !== undefined) result.artifact = artifact;
  return result;
}

export function identityOnly({ id, lane, scenario, client, clientVersion, inboundAPI, nativeBackend, host, source, expectedFailures }: Identity): Identity {
  return { id, lane, scenario, client, clientVersion, inboundAPI, nativeBackend, host, source,
    ...(expectedFailures?.length ? { expectedFailures } : {}) };
}

export function scope(filter: Selection) {
  const keys = Object.keys(filter);
  return keys.length === 0 ? "full-gateway" : keys.length === 1 && filter.lane ? "full-lane" : "filtered";
}

export function checkResults(rows: Identity[], results: Result[]) {
  return [
    ...reconcile(rows, results),
    ...results.filter(row => !row.invoked && row.outcome !== "passed").map(row => `client never invoked: ${row.id}`),
  ];
}
