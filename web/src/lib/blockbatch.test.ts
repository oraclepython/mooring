import { expect, it } from 'vitest';
import { branchPatch, nestedSteps } from './blockbatch';
import { armAt, fromBody } from './blockform';
import type { BatchOp } from './stores/batch';

const A = 'if=01a2421f-1f6d-7173-ac8f-e711a9bf8401';
const post = (body: unknown): BatchOp => ({ method: 'POST', path: `/v1/blocks/${A}/blocks`, body });
const patch = (body: unknown, path = `/v1/blocks/${A}`): BatchOp => ({ method: 'PATCH', path, body });

it('nested creates of a block with their branch; anything else counts as none', () => {
	expect(nestedSteps([patch({}), post({ branch: 'else' }), post(null), post('x'), post({ branch: 3 })], A)).toEqual([
		{ n: 1, branch: 'else' },
		{ n: 2, branch: '' },
		{ n: 3, branch: '' },
		{ n: 4, branch: '' }
	]);
});

it('the queued change of the branches of a block', () => {
	for (const k of ['elsifs', 'else', 'cases', 'default']) expect(branchPatch([post({}), patch({ [k]: null })], A)).toBe(1);
	expect(branchPatch([patch(null), patch('elsifs'), patch({ expr: {} }), patch({ else: null }, '/v1/blocks/other')], A)).toBeNull();
});

it('armAt is the arm a branch value names', () => {
	const m = fromBody('switch', { cases: [{ value: { text: '1' } }, { value: { text: '2' } }], default: { body: [] }, default_at: 1 });
	expect(armAt(m, 'cases/1')).toBe(m.arms[2].key);
	expect(armAt(m, 'default')).toBe(m.arms[1].key);
	for (const b of ['', 'cases/2', 'else']) expect(armAt(m, b)).toBeNull();
});
