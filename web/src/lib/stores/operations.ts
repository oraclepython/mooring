import { writable, get } from "svelte/store";
import { api } from "../api/client";

export type Step = { step: string; state: string; at: string };
export type Operation = {
  id: string;
  kind: string;
  steps: Step[];
  result?: { http_status: number; body: unknown };
  /** the user was shown how it ended */
  seen?: boolean;
} | null;
export type StepEvent = {
  id: string;
  kind: string;
  step: string;
  state: string;
  at: string;
};
export type ResultEvent = {
  id: string;
  kind: string;
  status: string;
  http_status: number;
  body: unknown;
};

/** The operation (deployment, restore or restart) whose console is open. */
export const operation = writable<Operation>(null);

/** startOperation opens the console for id and reads the steps already reported: the first ones are published before the 202 reaches the browser. */
export function startOperation(id: string, kind: string) {
  operation.set({ id, kind, steps: [] });
  if (kind === "deployment" || kind === "restart") void loadOperation(id, kind);
}

/** onDeployStep records the latest state of a step, one row per step name in order of arrival. */
export function onDeployStep(ev: StepEvent) {
  operation.update((o) => {
    if (!o || o.id !== ev.id) return o;
    const row = { step: ev.step, state: ev.state, at: ev.at };
    const i = o.steps.findIndex((s) => s.step === ev.step);
    const steps =
      i < 0 ? [...o.steps, row] : o.steps.map((s, j) => (j === i ? row : s));
    return { ...o, steps };
  });
}

export function onDeployResult(ev: ResultEvent) {
  operation.update((o) =>
    o && o.id === ev.id
      ? { ...o, result: { http_status: ev.http_status, body: ev.body } }
      : o,
  );
}

/** loadOperation reads the operation's steps and result from the API (after a reload or a missed event). */
export async function loadOperation(
  id: string,
  kind: "deployment" | "restart",
): Promise<void> {
  try {
    const r =
      kind === "deployment"
        ? await api.GET("/v1/deployments/{id}", { params: { path: { id } } })
        : await api.GET("/v1/dhcpd/restarts/{id}", {
            params: { path: { id } },
          });
    if (!r.data) return;
    const d = r.data as {
      status?: string;
      /** present while the deployment has not ended */
      operation?: string;
      problems?: string[];
      steps?: Step[];
      result?: { http_status: number; body: unknown };
    };
    // Open and without a result: it runs, or it waits for a person; only the operation tells which.
    let asks = false;
    if (d.operation && !d.result) {
      const o = await api.GET("/v1/operations/{id}", {
        params: { path: { id: d.operation } },
      });
      asks = o.data?.status === "needs_attention";
    }
    const cur = get(operation);
    if (cur?.id !== id) return; // its console was closed, or another one opened, meanwhile
    const mine = cur;
    let result = d.result ?? mine.result;
    if (!result && asks)
      result = {
        http_status: 409,
        body: {
          title: "This deployment waits for your answer",
          operation: d.operation,
          problems: d.problems,
        },
      };
    // Ended, and unknown to the API's ring (an API restart, or older than 20 operations): the row alone tells how.
    else if (
      !result &&
      kind === "deployment" &&
      !d.operation &&
      d.status &&
      d.status !== "running"
    )
      result =
        d.status === "applied"
          ? { http_status: 201, body: d }
          : {
              http_status: 409,
              body: {
                title: `The deployment ended as ${d.status}; details are on the Deployments page`,
              },
            };
    operation.set({
      id,
      kind,
      steps: mergeSteps(d.steps ?? [], mine.steps),
      result,
      seen: mine.seen,
    });
  } catch {
    // the console keeps what it has; the next event or reconnect tries again
  }
}

/** mergeSteps joins steps read from the API with those received live: one row per step, the later report wins, API order first. */
export function mergeSteps(read: Step[], live: Step[]): Step[] {
  // The API lists every report (start, then ok or failed): fold both lists to one row per step.
  const out: Step[] = [];
  for (const l of [...read, ...live]) {
    const i = out.findIndex((s) => s.step === l.step);
    if (i < 0) out.push({ ...l });
    // later wins; at the same instant an end (ok/failed) beats a start
    else if (
      Date.parse(l.at) > Date.parse(out[i].at) ||
      (Date.parse(l.at) === Date.parse(out[i].at) && out[i].state === "start")
    )
      out[i] = { ...l };
  }
  return out;
}
