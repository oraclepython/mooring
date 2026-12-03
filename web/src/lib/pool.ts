import type { components } from './api/schema';

type Pool = components['schemas']['Pool'];
export type RangeRow = { low: string; high: string };
/** PoolForm is what the pool form edits, as typed. */
export type PoolForm = { ranges: RangeRow[]; permits: string; peer: string };

export function poolFormOf(p: Pool | null): PoolForm {
	return {
		ranges: (p?.ranges ?? [{ low: '', high: '' }]).map((r) => ({ low: r.low, high: r.high ?? '' })),
		permits: (p?.permits ?? []).join('\n'),
		peer: p?.failover_peer ?? ''
	};
}

/** splitLines: one permit per line, trimmed, empties dropped. */
export const splitLines = (s: string): string[] => s.split('\n').map((l) => l.trim()).filter(Boolean);

const rangesOf = (rows: RangeRow[]) =>
	rows.filter((r) => r.low.trim() || r.high.trim()).map((r) => (r.high.trim() ? { low: r.low.trim(), high: r.high.trim() } : { low: r.low.trim() }));
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

type Body = Record<string, unknown>;

export function poolCreateBody(f: PoolForm): Body {
	const b: Body = { ranges: rangesOf(f.ranges) };
	const pm = splitLines(f.permits);
	if (pm.length) b.permits = pm;
	if (f.peer.trim()) b.failover_peer = f.peer.trim();
	return b;
}

/** poolPatchBody holds only what changed; whole lists are sent whole. */
export function poolPatchBody(orig: Pool, f: PoolForm): Body {
	const was = poolFormOf(orig);
	const b: Body = {};
	const rs = rangesOf(f.ranges);
	if (!same(rs, rangesOf(was.ranges))) b.ranges = rs;
	const pm = splitLines(f.permits);
	if (!same(pm, splitLines(was.permits))) b.permits = pm;
	if (f.peer.trim() !== was.peer.trim()) b.failover_peer = f.peer.trim() || null;
	return b;
}

const strs = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : []);

/** poolFormOfBody is the inverse of poolCreateBody/poolPatchBody, laid over base (the loaded pool's form for a PATCH step). */
export function poolFormOfBody(b: Body, base: PoolForm = poolFormOf(null)): PoolForm {
	const f: PoolForm = { ...base };
	if (Array.isArray(b.ranges)) f.ranges = (b.ranges as { low?: unknown; high?: unknown }[]).map((r) => ({ low: String(r?.low ?? ''), high: String(r?.high ?? '') }));
	if ('permits' in b) f.permits = strs(b.permits).join('\n');
	if ('failover_peer' in b) f.peer = typeof b.failover_peer === 'string' ? b.failover_peer : '';
	return f;
}
