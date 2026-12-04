import type { components } from './api/schema';

type Pool = components['schemas']['Pool'];
export type RangeRow = { low: string; high: string };
/** PermitRow is one permit as edited: a class permit (classId, className) or any other (text). */
export type PermitRow = { permit: string; kind: 'class' | 'other'; classId: string; className: string; text: string };
/** PoolForm is what the pool form edits, as typed. peer is a failover peer id; peerName the name the pool holds (for a peer no one declares). */
export type PoolForm = { ranges: RangeRow[]; permits: PermitRow[]; peer: string; peerName: string };

type PermitBody = { permit?: string; members_of?: string | null; class_name?: string; text?: string };

export const permitRowOf = (p: PermitBody): PermitRow =>
	'members_of' in p || 'class_name' in p
		? { permit: p.permit ?? 'allow', kind: 'class', classId: p.members_of ?? '', className: p.class_name ?? '', text: '' }
		: { permit: p.permit ?? 'allow', kind: 'other', classId: '', className: '', text: p.text ?? '' };

export function poolFormOf(p: Pool | null): PoolForm {
	return {
		ranges: (p?.ranges ?? [{ low: '', high: '' }]).map((r) => ({ low: r.low, high: r.high ?? '' })),
		permits: (p?.permits ?? []).map((x) => permitRowOf(x as PermitBody)),
		peer: p?.failover_peer ?? '',
		peerName: p?.failover_peer_name ?? ''
	};
}

/** permitsOf is the permits to send: a class permit by its class id (one with no class, a permit naming an undeclared class, is dropped), another by its text. */
export function permitsOf(rows: PermitRow[]): Body[] {
	const out: Body[] = [];
	for (const r of rows) {
		if (r.kind === 'class') {
			if (r.classId) out.push({ permit: r.permit, members_of: r.classId });
		} else if (r.text.trim()) out.push({ permit: r.permit, text: r.text.trim() });
	}
	return out;
}

const rangesOf = (rows: RangeRow[]) =>
	rows.filter((r) => r.low.trim() || r.high.trim()).map((r) => (r.high.trim() ? { low: r.low.trim(), high: r.high.trim() } : { low: r.low.trim() }));
type Body = Record<string, unknown>;
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

export function poolCreateBody(f: PoolForm): Body {
	const b: Body = { ranges: rangesOf(f.ranges) };
	const pm = permitsOf(f.permits);
	if (pm.length) b.permits = pm;
	if (f.peer) b.failover_peer = f.peer;
	return b;
}

/** poolPatchBody holds only what changed; whole lists are sent whole. */
export function poolPatchBody(orig: Pool, f: PoolForm): Body {
	const was = poolFormOf(orig);
	const b: Body = {};
	const rs = rangesOf(f.ranges);
	if (!same(rs, rangesOf(was.ranges))) b.ranges = rs;
	const pm = permitsOf(f.permits);
	if (!same(pm, permitsOf(was.permits)) || f.permits.length !== was.permits.length) b.permits = pm;
	if (f.peer !== was.peer) b.failover_peer = f.peer || null;
	return b;
}

/** poolFormOfBody is the inverse of poolCreateBody/poolPatchBody, laid over base (the loaded pool's form for a PATCH step). */
export function poolFormOfBody(b: Body, base: PoolForm = poolFormOf(null)): PoolForm {
	const f: PoolForm = { ...base };
	if (Array.isArray(b.ranges)) f.ranges = (b.ranges as { low?: unknown; high?: unknown }[]).map((r) => ({ low: String(r?.low ?? ''), high: String(r?.high ?? '') }));
	if (Array.isArray(b.permits)) f.permits = (b.permits as PermitBody[]).map(permitRowOf);
	if ('failover_peer' in b) {
		f.peer = typeof b.failover_peer === 'string' ? b.failover_peer : '';
		f.peerName = '';
	}
	return f;
}
