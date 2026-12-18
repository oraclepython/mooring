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
