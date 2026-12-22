import { describe, expect, it } from 'vitest';
import type { components } from './api/schema';
import { armPath, branchesOf, emptyBlock, errorsAt, errorsElsewhere, fromBlock, fromBody, newKey, toCreate, toPatch, toRequest, type BlockModel } from './blockform';

type Block = components['schemas']['Block'];
const NID = 'if=01a2421f-1f6d-7173-ac8f-e711a9bf8401';
const t = (text: string) => ({ text });
const ifBlock: Block = {
	kind: 'if',
	expr_text: 'known',
	body: [t('min-lease-time 60;'), { block: NID, kind: 'if' }],
	elsifs: [
		{ expr_text: 'a', body: [t('x;')] },
		{ expr_text: 'b', body: [t('y;')] }
	],
	else: { body: [t('z;')] }
};
const switchBlock: Block = {
	kind: 'switch',
	expr_text: 'option vendor-class-identifier',
	cases: [
		{ value_text: '"a"', body: [t('x;')] },
		{ value_text: '"b"', body: [] }
	],
	default: { body: [t('d;')] },
	default_at: 1
};
const onBlock: Block = { kind: 'on', events: ['release', 'commit'], body: [t('log(info, "x");')] };
const defineBlock: Block = { kind: 'define', name: 'f', params: ['a', 'b'], body: [t('return a;')] };
const same = (b: Block) => expect(toPatch(fromBlock(b), fromBlock(b))).toEqual({});

it('an if block goes to the form and back unchanged', () => {
	same(ifBlock);
	expect(toRequest(fromBlock(ifBlock))).toEqual({
		expr: t('known'),
		body: [t('min-lease-time 60;'), { block: NID }],
		elsifs: [
			{ elsif: 0, expr: t('a'), body: [t('x;')] },
			{ elsif: 1, expr: t('b'), body: [t('y;')] }
		],
		else: { body: [t('z;')] }
	});
});

it('a switch, on and define go to the form and back unchanged', () => {
	for (const b of [switchBlock, onBlock, defineBlock]) same(b);
	expect(toRequest(fromBlock(switchBlock))).toEqual({
		expr: t('option vendor-class-identifier'),
		cases: [
			{ case: 0, value: t('"a"'), body: [t('x;')] },
			{ case: 1, value: t('"b"'), body: [] }
		],
		default: { body: [t('d;')] },
		default_at: 1
	});
	expect(toRequest(fromBlock(onBlock))).toEqual({ events: ['release', 'commit'], body: [t('log(info, "x");')] });
	expect(toRequest(fromBlock(defineBlock))).toEqual({ name: 'f', params: ['a', 'b'], body: [t('return a;')] });
});

it('changing one elsif sends the whole list in full, with its references', () => {
	const m = fromBlock(ifBlock);
	m.arms[1].head = 'c';
	expect(toPatch(m, fromBlock(ifBlock))).toEqual({
		elsifs: [
			{ elsif: 0, expr: t('a'), body: [t('x;')] },
			{ elsif: 1, expr: t('c'), body: [t('y;')] }
		]
	});
});

it('moving an elsif keeps its reference', () => {
	const m = fromBlock(ifBlock);
	[m.arms[0], m.arms[1]] = [m.arms[1], m.arms[0]];
	expect(toPatch(m, fromBlock(ifBlock))).toEqual({
		elsifs: [
			{ elsif: 1, expr: t('b'), body: [t('y;')] },
			{ elsif: 0, expr: t('a'), body: [t('x;')] }
		]
	});
});

it('a new case has no reference', () => {
	const m = fromBlock(switchBlock);
	m.arms.push({ key: newKey(), kind: 'case', head: '"c"', lines: [{ key: newKey(), text: 'n;' }] });
	const p = toPatch(m, fromBlock(switchBlock));
	expect(Object.keys(p)).toEqual(['cases']);
	expect((p.cases as object[])[2]).toStrictEqual({ value: t('"c"'), body: [t('n;')] });
});

it('moving only the default sends only default_at', () => {
	const m = fromBlock(switchBlock);
	[m.arms[1], m.arms[2]] = [m.arms[2], m.arms[1]];
	expect(toPatch(m, fromBlock(switchBlock))).toEqual({ default_at: 2 });
});

it('removing the default sends null and no default_at', () => {
	const m = fromBlock(switchBlock);
	m.arms.splice(1, 1);
	expect(toPatch(m, fromBlock(switchBlock))).toStrictEqual({ default: null });
});

it('adding a default sends its place', () => {
	const was: Block = { ...switchBlock, default: null, default_at: null };
	const m = fromBlock(was);
	m.arms.push({ key: newKey(), kind: 'default', head: '', lines: [{ key: newKey(), text: 'd;' }] });
	expect(toPatch(m, fromBlock(was))).toEqual({ default: { body: [t('d;')] }, default_at: 2 });
});

it('a switch never sends a body', () => {
	const m = emptyBlock('switch');
	m.lines = [{ key: newKey(), text: 'x;' }];
	expect(toRequest(m)).not.toHaveProperty('body');
	expect(toCreate(m)).not.toHaveProperty('body');
	expect(toRequest(fromBlock(switchBlock))).not.toHaveProperty('body');
});

it('create leaves out what is empty', () => {
	expect(toCreate(emptyBlock('if'))).toStrictEqual({ kind: 'if', expr: t(''), body: [t('')] });
	expect(toCreate(emptyBlock('switch'))).toStrictEqual({ kind: 'switch', expr: t('') });
	expect(toCreate(emptyBlock('on'))).toStrictEqual({ kind: 'on', events: [], body: [t('')] });
	const m = emptyBlock('define');
	m.params = ' a, b  c,';
	expect(toCreate(m)).toStrictEqual({ kind: 'define', name: '', params: ['a', 'b', 'c'], body: [t('')] });
});

it('a queued patch laid over the block gives the edited form again', () => {
	const patches: [Block, Record<string, unknown>][] = [
		[ifBlock, { expr: t('n'), elsifs: [{ elsif: 1, expr: t('b'), body: [t('y;'), { block: NID }] }, { expr: t('q'), body: [] }], else: null }],
		[ifBlock, { body: [t('only;')], else: { body: [] } }],
		[switchBlock, { expr: t('e'), cases: [{ case: 1, value: t('"b"'), body: [] }], default_at: 0 }],
		[switchBlock, { default: null }],
		[switchBlock, { default_at: 2 }],
		[{ ...switchBlock, default: null, default_at: null }, { default: { body: [t('d;')] }, default_at: 1 }],
		[onBlock, { events: ['expiry'] }],
		[defineBlock, { name: 'g', params: ['z'] }]
	];
	for (const [b, p] of patches) expect(toPatch(fromBody(b.kind!, p, fromBlock(b)), fromBlock(b))).toEqual(p);
});

it('a queued new block gives its form again', () => {
	const body = { kind: 'if', expr: t('k'), body: [t('a;')], elsifs: [{ expr: t('e'), body: [] }] };
	expect(toCreate(fromBody('if', body))).toEqual(body);
});

it('laying a body over a block does not change the block', () => {
	const was = fromBlock(ifBlock);
	const copy = JSON.stringify(was);
	const m = fromBody('if', { expr: t('n') }, was);
	m.lines[0].text = 'changed';
	m.arms[0].lines[0].text = 'changed';
	expect(JSON.stringify(was)).toBe(copy);
});

it('a malformed queued body does not throw', () => {
	const bad = [{ elsifs: 5 }, { cases: [null] }, { expr: 'x' }, { body: [{}] }, { body: [null, 4] }, { else: 3, default: 'x', default_at: 'y', events: 'z', name: 1, params: [2] }, { elsifs: [{ expr: null, body: 7 }] }];
	for (const k of ['if', 'switch', 'on', 'define'] as const) {
		for (const b of bad) {
			expect(() => toRequest(fromBody(k, b as Record<string, unknown>))).not.toThrow();
			expect(() => toRequest(fromBody(k, b as Record<string, unknown>, fromBlock(ifBlock)))).not.toThrow();
		}
	}
	expect(toPatch(fromBody('if', { elsifs: 5, expr: 'x' }, fromBlock(ifBlock)), fromBlock(ifBlock))).toEqual({});
});

it('says where a nested block can go and where an arm is', () => {
	const m: BlockModel = fromBlock(ifBlock);
	expect(branchesOf(m)).toEqual([
		{ value: '', label: 'if' },
		{ value: 'elsif/0', label: 'elsif a' },
		{ value: 'elsif/1', label: 'elsif b' },
		{ value: 'else', label: 'else' }
	]);
	const s = fromBlock(switchBlock);
	expect(branchesOf(s)).toEqual([
		{ value: 'cases/0', label: 'case "a"' },
		{ value: 'default', label: 'default' },
		{ value: 'cases/1', label: 'case "b"' }
	]);
	expect(branchesOf(fromBlock(onBlock))).toEqual([{ value: '', label: 'on' }]);
	expect(m.arms.map((_, i) => armPath(m, i))).toEqual(['elsifs[0]', 'elsifs[1]', 'else']);
	expect(s.arms.map((_, i) => armPath(s, i))).toEqual(['cases[0]', 'default', 'cases[1]']);
});

it('errors are found by path', () => {
	const e = (path: string, message: string) => ({ path, code: 'c', message });
	const p = { status: 422, title: 'bad', errors: [e('expr.text', 'one'), e('body[10].text', 'two'), e('name', 'three')] };
	expect(errorsAt(p, 'expr')).toEqual(['one']);
	expect(errorsAt(p, 'body[1]')).toEqual([]);
	expect(errorsAt(p, 'body')).toEqual(['two']);
	expect(errorsAt(null, 'expr')).toEqual([]);
	expect(errorsElsewhere(p, ['expr', 'body[1]'])).toEqual({ status: 422, title: 'bad', errors: [p.errors[1], p.errors[2]] });
	expect(errorsElsewhere(p, ['expr', 'body[10]', 'name'])).toBeNull();
	expect(errorsElsewhere({ ...p, detail: 'd' }, ['expr', 'body[10]', 'name'])).toEqual({ status: 422, title: 'bad', detail: 'd', errors: [] });
	expect(errorsElsewhere(null, [])).toBeNull();
	const bare = { status: 409, title: 'conflict' };
	expect(errorsElsewhere(bare, ['expr'])).toBe(bare);
});
