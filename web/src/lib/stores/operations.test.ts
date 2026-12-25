import { get } from "svelte/store";
import { beforeEach, expect, it, vi } from "vitest";

const GET = vi.fn();
vi.mock("../api/client", () => ({
  api: { GET: (...a: unknown[]) => GET(...a) },
}));
import {
  loadOperation,
  onDeployResult,
  onDeployStep,
  operation,
  startOperation,
} from "./operations";

const ev = (id: string, step: string, state: string, at = "t") => ({
  id,
  kind: "deployment",
  step,
  state,
  at,
});
beforeEach(() => {
  GET.mockReset();
  operation.set(null);
});

it("steps accumulate in order, one row per step with the latest state", () => {
  startOperation("d1", "deployment");
  onDeployStep(ev("d1", "test", "start"));
  onDeployStep(ev("d1", "backup", "start"));
  onDeployStep(ev("d1", "test", "ok", "t2"));
  expect(get(operation)?.steps).toEqual([
    { step: "test", state: "ok", at: "t2" },
    { step: "backup", state: "start", at: "t" },
  ]);
});

it("events for another id are ignored; the result is stored", () => {
  startOperation("d1", "deployment");
  onDeployStep(ev("other", "test", "start"));
  onDeployResult({
    id: "other",
    kind: "deployment",
    status: "applied",
    http_status: 201,
    body: {},
  });
  expect(get(operation)?.steps).toEqual([]);
  expect(get(operation)?.result).toBeUndefined();
  onDeployResult({
    id: "d1",
    kind: "deployment",
    status: "applied",
    http_status: 201,
    body: { id: "d1" },
  });
  expect(get(operation)?.result).toEqual({
    http_status: 201,
    body: { id: "d1" },
  });
});

it("loadOperation fills steps and result from GET", async () => {
  GET.mockResolvedValue({
    data: {
      id: "d1",
      steps: [{ step: "test", state: "ok", at: "t" }],
      result: { http_status: 422, body: { title: "x" } },
    },
  });
  operation.set({ id: "d1", kind: "deployment", steps: [] });
  await loadOperation("d1", "deployment");
  expect(GET).toHaveBeenCalledWith("/v1/deployments/{id}", {
    params: { path: { id: "d1" } },
  });
  expect(get(operation)).toEqual({
    id: "d1",
    kind: "deployment",
    steps: [{ step: "test", state: "ok", at: "t" }],
    result: { http_status: 422, body: { title: "x" } },
  });
  GET.mockResolvedValue({ data: { id: "r1", steps: [] } });
  operation.set({ id: "r1", kind: "restart", steps: [] });
  await loadOperation("r1", "restart");
  expect(GET).toHaveBeenLastCalledWith("/v1/dhcpd/restarts/{id}", {
    params: { path: { id: "r1" } },
  });
});

import { mergeSteps } from "./operations";
it("mergeSteps keeps the later report per step", () => {
  const read = [{ step: "test", state: "start", at: "2026-12-18T00:00:01Z" }];
  const live = [
    { step: "test", state: "ok", at: "2026-12-18T00:00:02Z" },
    { step: "backup", state: "start", at: "2026-12-18T00:00:03Z" },
  ];
  expect(mergeSteps(read, live).map((s) => s.step + ":" + s.state)).toEqual([
    "test:ok",
    "backup:start",
  ]);
});

it("mergeSteps folds the API list (one entry per report) to one row per step", () => {
  const read = [
    { step: "test", state: "start", at: "2026-12-18T00:00:01Z" },
    { step: "test", state: "ok", at: "2026-12-18T00:00:02Z" },
    { step: "backup", state: "start", at: "2026-12-18T00:00:02Z" },
  ];
  expect(mergeSteps(read, []).map((s) => s.step + ":" + s.state)).toEqual([
    "test:ok",
    "backup:start",
  ]);
});

it("mergeSteps compares at as instants, not strings", () => {
  const read = [{ step: "test", state: "start", at: "2026-12-18T10:00:05.5Z" }];
  const live = [{ step: "test", state: "ok", at: "2026-12-18T10:00:06Z" }];
  // as strings "…06Z" < "…05.5Z" would not hold either way; the reverse pair is the trap
  expect(mergeSteps(read, live)[0].state).toBe("ok");
  const a = [{ step: "t", state: "start", at: "2026-12-18T10:00:05Z" }];
  const b = [{ step: "t", state: "ok", at: "2026-12-18T10:00:05.5Z" }];
  expect(mergeSteps(a, b)[0].state).toBe("ok");
});

it("a deployment unknown to the ring shows its row as the result", async () => {
  GET.mockResolvedValue({
    data: { id: "d9", status: "failed", steps: [] },
  });
  operation.set({ id: "d9", kind: "deployment", steps: [] });
  await loadOperation("d9", "deployment");
  expect(get(operation)?.result?.body).toEqual({
    title:
      "The deployment ended as failed; details are on the Deployments page",
  });
  GET.mockResolvedValue({ data: { id: "d8", status: "applied" } });
  operation.set({ id: "d8", kind: "deployment", steps: [] });
  await loadOperation("d8", "deployment");
  expect(get(operation)?.result?.http_status).toBe(201);
  GET.mockResolvedValue({ data: { id: "d7", status: "running" } });
  operation.set({ id: "d7", kind: "deployment", steps: [] });
  await loadOperation("d7", "deployment");
  expect(get(operation)?.result).toBeUndefined();
});

it("an answer that comes after its console was closed is dropped", async () => {
  let answer: (v: unknown) => void = () => {};
  GET.mockReturnValue(new Promise((r) => (answer = r)));
  operation.set({ id: "d1", kind: "deployment", steps: [] });
  const load = loadOperation("d1", "deployment");
  operation.set(null);
  answer({ data: { id: "d1", status: "applied", steps: [] } });
  await load;
  expect(get(operation)).toBeNull();
});

const stored = [{ step: "restart", state: "failed", at: "2026-12-25T10:00:00Z" }];

it.each(["interrupted", "running"])(
  "after a restart of the API an unresolved deployment (row %s) shows its stored steps and the question",
  async (status) => {
    GET.mockImplementation(async (path: string) =>
      path === "/v1/deployments/{id}"
        ? { data: { id: "u1", status, operation: "u1", steps: stored, problems: ["dhcpd does not run"] } }
        : { data: { id: "u1", status: "needs_attention" } },
    );
    operation.set({ id: "u1", kind: "deployment", steps: [] });
    await loadOperation("u1", "deployment");
    expect(get(operation)?.steps).toEqual(stored);
    expect(get(operation)?.result).toEqual({
      http_status: 409,
      body: {
        title: "This deployment waits for your answer",
        operation: "u1",
        problems: ["dhcpd does not run"],
      },
    });
  },
);

it("an open deployment that only runs has no result yet", async () => {
  GET.mockImplementation(async (path: string) =>
    path === "/v1/deployments/{id}"
      ? { data: { id: "u2", status: "running", operation: "u2", steps: stored } }
      : { data: { id: "u2", status: "running" } },
  );
  operation.set({ id: "u2", kind: "deployment", steps: [] });
  await loadOperation("u2", "deployment");
  expect(get(operation)?.result).toBeUndefined();
});

it("an ended deployment with stored steps and no result shows its row as the result", async () => {
  GET.mockResolvedValue({ data: { id: "u3", status: "applied", steps: stored } });
  operation.set({ id: "u3", kind: "deployment", steps: [] });
  await loadOperation("u3", "deployment");
  expect(get(operation)?.result?.http_status).toBe(201);
});
