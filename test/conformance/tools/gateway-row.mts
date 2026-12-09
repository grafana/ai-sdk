import { command } from "./gateway-runtime.mts";

export interface Execution<S extends string = string> {
  outcome: "passed" | "failed" | "not-executed";
  invoked: boolean;
  stage: S;
  errors: string[];
  artifact?: string;
}

export function addRowErrors<S extends string>(result: Pick<Execution<S>, "errors" | "stage">, stage: NoInfer<S>, errors: string[]) {
  if (!errors.length) return;
  if (!result.errors.length) result.stage = stage;
  result.errors.push(...errors);
}

export async function invokeClient(result: Pick<Execution, "invoked" | "outcome">, file: string, args: string[], options?: Parameters<typeof command>[2]) {
  if (!result.invoked) result.outcome = "not-executed";
  return command(file, args, { ...options, onSpawn: () => {
    result.invoked = true;
    result.outcome = "failed";
  } });
}

export async function runRows<Row, Stage extends string>(rows: readonly Row[], {
  signal, stage, attempt, record,
}: {
  signal: AbortSignal;
  stage: Stage;
  attempt: (row: Row, execution: Execution<Stage>, index: number) => Promise<(() => void) | void>;
  record: (row: Row, execution: Execution<Stage>) => void;
}) {
  for (const [index, row] of rows.entries()) {
    const execution: Execution<Stage> = { stage, invoked: false, outcome: "not-executed", errors: [] };
    let save: (() => void) | void = undefined;
    if (signal.aborted) execution.errors.push("run canceled before invocation");
    else {
      try { save = await attempt(row, execution, index); }
      catch (error) {
        execution.errors.push(String(error));
        delete execution.artifact;
      }
      if (!execution.invoked && !execution.errors.length) execution.errors.push("client never invoked");
      if (execution.invoked) execution.outcome = execution.errors.length ? "failed" : "passed";
      try { save?.(); }
      catch (error) {
        addRowErrors(execution, stage, [`saving row evidence: ${error}`]);
        if (execution.invoked) execution.outcome = "failed";
        delete execution.artifact;
      }
    }
    record(row, execution);
  }
}
