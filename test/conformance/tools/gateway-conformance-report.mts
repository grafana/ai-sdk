import { reconcile } from "./gateway-matrix.mts";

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

export function scope(filter: Selection) {
  const keys = Object.keys(filter);
  return keys.length === 0 ? "full-gateway" : keys.length === 1 && filter.lane ? "full-lane" : "filtered";
}

export function checkResults(rows: readonly Pick<Identity, "id">[], results: readonly Pick<Result, "id" | "invoked" | "outcome">[]) {
  return [
    ...reconcile(rows, results),
    ...results.filter(row => !row.invoked && row.outcome !== "passed").map(row => `client never invoked: ${row.id}`),
  ];
}
