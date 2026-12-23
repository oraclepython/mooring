import type { components } from './api/schema';
import type { Problem } from './api/client';

type Block = components['schemas']['Block'];
type BodyItem = components['schemas']['BodyItem'];

export type BlockKind = 'if' | 'switch' | 'on' | 'define';
export const KINDS: BlockKind[] = ['if', 'switch', 'on', 'define'];
/** a body line: a statement's text, or a nested block (by id), which is only placed here */
export type Line = { key: number; text: string; block?: string };
/** a branch; from is the index of the branch it was read as (undefined: new) */
export type Arm = { key: number; kind: 'elsif' | 'else' | 'case' | 'default'; from?: number; head: string; lines: Line[] };
export type BlockModel = { kind: BlockKind; expr: string; events: string[]; name: string; params: string; lines: Line[]; arms: Arm[] };

let last = 0;
export const newKey = () => ++last;

const blank = (): Line => ({ key: newKey(), text: '' });
const bare = (kind: BlockKind): BlockModel => ({ kind, expr: '', events: [], name: '', params: '', lines: [], arms: [] });

export function emptyBlock(kind: BlockKind): BlockModel {
	return { ...bare(kind), lines: kind === 'switch' ? [] : [blank()] };
}

// Both a GET answer and a queued request body are read through these; the latter comes from
// localStorage, so nothing is assumed about its shape.
type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);
const str = (v: unknown) => (typeof v === 'string' ? v : '');
const int = (v: unknown) => (typeof v === 'number' && Number.isInteger(v) ? v : undefined);
const strings = (v: unknown) => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : undefined);
const textOf = (v: unknown) => (isObj(v) ? str(v.text) : '');

function linesOf(items: unknown): Line[] {
	if (!Array.isArray(items)) return [];
	return items.filter(isObj).flatMap((it: BodyItem): Line[] => {
		if (typeof it.block === 'string') return [{ key: newKey(), text: '', block: it.block }];
		return typeof it.text === 'string' ? [{ key: newKey(), text: it.text }] : [];
	});
}

const arm = (kind: Arm['kind'], head: string, body: unknown, from?: number): Arm => ({ key: newKey(), kind, ...(from === undefined ? {} : { from }), head, lines: linesOf(body) });

/** the cases with the default standing after `at` of them */
function withDefault(cases: Arm[], def: Arm | undefined, at: number): Arm[] {
	if (!def) return cases;
	const i = Math.max(0, Math.min(at, cases.length));
	return [...cases.slice(0, i), def, ...cases.slice(i)];
}

export function fromBlock(b: Block): BlockModel {
	const kind = b.kind as BlockKind;
	const m: BlockModel = { ...bare(kind), expr: b.expr_text ?? '', events: [...(b.events ?? [])], name: b.name ?? '', params: (b.params ?? []).join(', '), lines: linesOf(b.body) };
	if (kind === 'if') {
		m.arms = (b.elsifs ?? []).map((x, i) => arm('elsif', x.expr_text ?? '', x.body, i));
		if (b.else) m.arms.push(arm('else', '', b.else.body));
	} else if (kind === 'switch') {
		const cases = (b.cases ?? []).map((x, i) => arm('case', x.value_text ?? '', x.body, i));
		m.arms = withDefault(cases, b.default ? arm('default', '', b.default.body) : undefined, b.default_at ?? cases.length);
	}
	return m;
}

/** A request body queued in the batch, laid over the block it changes (or over nothing, for a new block). */
export function fromBody(kind: BlockKind, body: Record<string, unknown>, base?: BlockModel): BlockModel {
	const m: BlockModel = base ? (JSON.parse(JSON.stringify(base)) as BlockModel) : bare(kind);
	m.kind = kind;
	if (isObj(body.expr) && typeof body.expr.text === 'string') m.expr = body.expr.text;
	m.events = strings(body.events) ?? m.events;
	if (typeof body.name === 'string') m.name = body.name;
	m.params = strings(body.params)?.join(', ') ?? m.params;
	if (Array.isArray(body.body)) m.lines = linesOf(body.body);

	const of = (k: Arm['kind']) => m.arms.filter((a) => a.kind === k);
	const list = (k: 'elsif' | 'case', v: unknown, head: string) => (Array.isArray(v) ? v.filter(isObj).map((x) => arm(k, textOf(x[head]), x.body, int(x[k]))) : of(k));
	const single = (k: 'else' | 'default') => {
		const v = body[k];
		if (v === null) return undefined;
		return isObj(v) ? arm(k, '', v.body) : of(k)[0];
	};
	if (kind === 'if') {
		const other = single('else');
		m.arms = [...list('elsif', body.elsifs, 'expr'), ...(other ? [other] : [])];
	} else if (kind === 'switch') {
		const was = m.arms.findIndex((a) => a.kind === 'default');
		const cases = list('case', body.cases, 'value');
		m.arms = withDefault(cases, single('default'), int(body.default_at) ?? (was < 0 ? cases.length : was));
	} else m.arms = [];
	return m;
}

const bodyOf = (lines: Line[]) => lines.map((l) => (l.block ? { block: l.block } : { text: l.text }));
const ref = (k: 'elsif' | 'case', a: Arm) => (a.from === undefined ? {} : { [k]: a.from });

/** The complete content of the block as a request body. */
export function toRequest(m: BlockModel): Record<string, unknown> {
	const body = bodyOf(m.lines);
	const other = (k: 'else' | 'default') => {
		const a = m.arms.find((x) => x.kind === k);
		return a ? { body: bodyOf(a.lines) } : null;
	};
	switch (m.kind) {
		case 'if':
			return {
				expr: { text: m.expr },
				body,
				elsifs: m.arms.filter((a) => a.kind === 'elsif').map((a) => ({ ...ref('elsif', a), expr: { text: a.head }, body: bodyOf(a.lines) })),
				else: other('else')
			};
		case 'switch': {
			const at = m.arms.findIndex((a) => a.kind === 'default');
			return {
				expr: { text: m.expr },
				cases: m.arms.filter((a) => a.kind === 'case').map((a) => ({ ...ref('case', a), value: { text: a.head }, body: bodyOf(a.lines) })),
				default: other('default'),
				...(at < 0 ? {} : { default_at: at })
			};
		}
		case 'on':
			return { events: [...m.events], body };
		case 'define':
			return { name: m.name, params: m.params.split(/[\s,]+/).filter(Boolean), body };
	}
}

export function toCreate(m: BlockModel): Record<string, unknown> {
	const out: Record<string, unknown> = { kind: m.kind, ...toRequest(m) };
	for (const k of ['else', 'default']) if (out[k] === null) delete out[k];
	for (const k of ['elsifs', 'cases']) if (Array.isArray(out[k]) && !(out[k] as unknown[]).length) delete out[k];
	return out;
}

export function toPatch(m: BlockModel, was: BlockModel): Record<string, unknown> {
	const before = toRequest(was);
	return Object.fromEntries(Object.entries(toRequest(m)).filter(([k, v]) => JSON.stringify(v) !== JSON.stringify(before[k])));
}

/** the number of arms of the same kind before arm i */
export const armIndex = (m: BlockModel, i: number) => m.arms.slice(0, i).filter((a) => a.kind === m.arms[i].kind).length;

/** the request path of arm i */
export function armPath(m: BlockModel, i: number): string {
	const k = m.arms[i].kind;
	return k === 'else' || k === 'default' ? k : `${k}s[${armIndex(m, i)}]`;
}

/** the value that names arm i as the place of a nested block */
function branchOf(m: BlockModel, i: number): string {
	const k = m.arms[i].kind;
	return k === 'elsif' || k === 'case' ? `${k === 'case' ? 'cases' : 'elsif'}/${armIndex(m, i)}` : k;
}

/** the key of the arm a branch value names; null for the block's own body and for a branch it has not */
export const armAt = (m: BlockModel, branch: string): number | null => m.arms.find((_, i) => branchOf(m, i) === branch)?.key ?? null;

/** a place for a nested block; text: the API's own text of that branch, sent back so that a moved one is refused */
export type BranchChoice = { value: string; label: string; text?: string };

/** the choices with the texts of `b`, the block as read, verbatim */
export const withTexts = (choices: BranchChoice[], b: Block): BranchChoice[] =>
	choices.map((c) => {
		const [list, i] = c.value.split('/');
		const text = list === 'elsif' ? b.elsifs?.[Number(i)]?.expr_text : list === 'cases' ? b.cases?.[Number(i)]?.value_text : undefined;
		return text === undefined ? c : { ...c, text };
	});

/** where a nested block can go */
export function branchesOf(m: BlockModel): BranchChoice[] {
	const own = m.kind === 'switch' ? [] : [{ value: '', label: m.kind }];
	return [
		...own,
		...m.arms.map((a, i) => ({
			value: branchOf(m, i),
			label: a.head ? `${a.kind} ${a.head}` : a.kind
		}))
	];
}

const under = (at: string | undefined, path: string) => at !== undefined && (at === path || at.startsWith(`${path}.`) || at.startsWith(`${path}[`));

export function errorsAt(p: Problem | null, path: string): string[] {
	return (p?.errors ?? []).filter((e) => under(e.path, path)).map((e) => e.message);
}

/** The problem with what no field of `paths` shows; null when the fields show all of it. */
export function errorsElsewhere(p: Problem | null, paths: string[]): Problem | null {
	if (!p?.errors?.length) return p;
	const errors = p.errors.filter((e) => !paths.some((path) => under(e.path, path)));
	return errors.length || p.findings?.length || p.detail ? { ...p, errors } : null;
}

/** what a block's first line shows after its kind */
export const headerOf = (b: Block) => b.expr_text || (b.events?.length ? b.events.join(' or ') : (b.name ?? ''));
