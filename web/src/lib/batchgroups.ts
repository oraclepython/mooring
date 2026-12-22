import { entityRoute } from './api/paths';
import type { BatchOp } from './stores/batch';

/** Entity is the batch answer's entry for an id some step creates or uses. */
export type Entity = { id: string; kind: string; name?: string; steps: number[]; created_at?: number; deleted_at?: number };

/** Group is the steps on one entity (or the global scope and comments), in queue order; steps are indices into the queue. */
export type Group = { key: string; id?: string; kind: string; title: string; steps: number[]; created: boolean; href: string | null };

export const GLOBAL_TITLE = 'Global and comments';

const ID = /^[a-z0-9-]+=[0-9a-f-]+$/;

/** FAMILY is the entity kind a create route's collection makes. */
const FAMILY: Record<string, string> = {
	reservations: 'host',
	subnets: 'subnet',
	pools: 'pool',
	'shared-networks': 'shared-network',
	groups: 'group',
	classes: 'class',
	subclasses: 'subclass',
	'failover-peers': 'failover-peer',
	'option-spaces': 'option-space',
	'option-definitions': 'option-def',
	keys: 'key',
	zones: 'zone'
};

type Own = { id?: string; kind: string } | null;

/** ownOf is the entity a step is on: the path's id, the created id of a create (or a new, unnamed one), null for the global scope and comments. */
function ownOf(op: BatchOp): Own {
	const seg = op.path.replace(/^\/v1\//, '').split('/');
	// A block is its own: its path does not say which scope holds it.
	if (seg[0] === 'blocks') return ID.test(seg[1] ?? '') ? { id: seg[1], kind: seg[1].slice(0, seg[1].indexOf('=')) } : null;
	const kind = FAMILY[seg[0]];
	if (!kind) return null;
	if (seg.length === 1) {
		const id = (op.body as { id?: unknown } | undefined)?.id;
		return typeof id === 'string' && ID.test(id) ? { id, kind: id.slice(0, id.indexOf('=')) } : { kind };
	}
	return ID.test(seg[1]) ? { id: seg[1], kind: seg[1].slice(0, seg[1].indexOf('=')) } : null;
}

/** bodyName is the name a create body gives its entity: name, network, the first range, or data. */
function bodyName(body: unknown): string | undefined {
	const b = (body ?? {}) as { name?: unknown; network?: unknown; data?: unknown; ranges?: { low?: string; high?: string }[] };
	if (typeof b.name === 'string' && b.name) return b.name;
	if (typeof b.network === 'string' && b.network) return b.network;
	const r = b.ranges?.[0];
	if (r?.low) return r.high ? `${r.low}-${r.high}` : r.low;
	if (typeof b.data === 'string' && b.data) return b.data;
	return undefined;
}

/** groupSteps groups the queue by each step's own entity, in order of first appearance; the global scope and comments make one group. entities, from a dry run, name the groups whose create body does not. */
export function groupSteps(ops: BatchOp[], entities: Entity[] = []): Group[] {
	const groups: Group[] = [];
	const at = new Map<string, Group>();
	ops.forEach((op, i) => {
		const own = ownOf(op);
		const key = own ? (own.id ?? `new:${i}`) : 'global';
		let g = at.get(key);
		if (!g) {
			const created = op.method === 'POST' && !!own && op.path.replace(/^\/v1\//, '').indexOf('/') < 0;
			const name = (created ? bodyName(op.body) : undefined) ?? entities.find((e) => e.id === own?.id)?.name ?? own?.id;
			g = own
				? { key, id: own.id, kind: own.kind, title: op.path.startsWith('/v1/blocks/') ? `${own.kind} block ${own.id}` : `${own.kind} ${name ?? '(new)'}`, steps: [], created, href: null }
				: { key, kind: '', title: GLOBAL_TITLE, steps: [], created: false, href: null };
			// A group links to the entity's page when the draft already has it: not one a step creates.
			if (own?.id && !created) g.href = entityRoute(own.id);
			at.set(key, g);
			groups.push(g);
		}
		g.steps.push(i);
		// A block's page is the one a step on it was queued from.
		if (!g.href && g.id && op.form && op.path.startsWith('/v1/blocks/')) g.href = new URL(op.form, 'http://x').pathname;
	});
	return groups;
}
