import { fireEvent, render, screen } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { checked, stubCheck } from '../testing';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { batch, clear } from '../stores/batch';
import StatementsEditor from './StatementsEditor.svelte';
import { createRawSnippet } from 'svelte';
const afterSnippet = createRawSnippet((s: () => { name?: string }) => ({ render: () => `<span>after:${s().name}</span>` }));

const p = (name: string, type: object, extra = {}) => ({ name, kind: 'parameter', type, allowed: [], no_effect: [], repeatable: false, inherited: true, expression: false, meaning: '', sample: '', ...extra });
vi.mock('../stores/catalogue', async (orig) => ({
	...(await orig<typeof import('../stores/catalogue')>()),
	parameters: async () => [p('default-lease-time', { kind: 'duration' }, { section: 'leases' }), p('max-lease-time', { kind: 'duration' }, { section: 'leases' }), p('ddns-hostname', { kind: 'text' }, { section: 'ddns' })]
}));

beforeEach(() => {
	clear();
	stubCheck();
});
afterEach(() => vi.unstubAllGlobals());
type Body = { statement: string } | { name: string; value: string };
const stmtOp = (kind: 'add' | 'delete', body: Body, replace?: string) => ({
	method: (kind === 'add' ? 'POST' : 'DELETE') as 'POST' | 'DELETE',
	path: '/v1/x/statements',
	body: kind === 'add' ? { ...body, ...(replace ? { replace } : {}) } : body
});
const props = (extra = {}) => ({ scope: 'subnet' as const, statements: [], onadd: async () => null, ondelete: async () => null, onreload: () => {}, onqueue: stmtOp, ...extra });

it('a duration parameter is added as name and seconds', async () => {
	render(StatementsEditor, props());
	await fireEvent.click(screen.getByRole('button', { name: '+ statement' }));
	await fireEvent.input(screen.getByLabelText('New statement parameter'), { target: { value: 'default-lease-time' } });
	await fireEvent.input(await screen.findByLabelText('New statement value'), { target: { value: '1' } });
	await fireEvent.change(screen.getByLabelText('New statement value unit'), { target: { value: 'hours' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[0].body).toEqual({ name: 'default-lease-time', value: '3600' });
});

it('editing a known statement sends name, value and replace', async () => {
	const statements = [{ text: 'max-lease-time 7200', name: 'max-lease-time', value: '7200' }];
	render(StatementsEditor, props({ statements }));
	await fireEvent.click(screen.getByRole('button', { name: 'Edit statement max-lease-time 7200' }));
	await fireEvent.input(await screen.findByLabelText('Statement max-lease-time'), { target: { value: '3' } });
	await fireEvent.change(screen.getByLabelText('Statement max-lease-time unit'), { target: { value: 'hours' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[0].body).toEqual({ name: 'max-lease-time', value: '10800', replace: 'max-lease-time 7200' });
});

it('an expression statement is edited as text', async () => {
	const statements = [{ text: 'ddns-hostname = concat("a", "b");', name: 'ddns-hostname', value: '= concat("a", "b")' }];
	render(StatementsEditor, props({ statements }));
	await fireEvent.click(screen.getByRole('button', { name: 'Edit statement ddns-hostname = concat("a", "b");' }));
	const i = (await screen.findByLabelText('Statement ddns-hostname = concat("a", "b");')) as HTMLInputElement;
	expect(i.value).toBe('ddns-hostname = concat("a", "b");');
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[0].body).toEqual({ statement: 'ddns-hostname = concat("a", "b");', replace: 'ddns-hostname = concat("a", "b");' });
});

it('as text switches to one input', async () => {
	render(StatementsEditor, props());
	await fireEvent.click(screen.getByRole('button', { name: '+ statement' }));
	await fireEvent.click(screen.getByRole('button', { name: 'as text' }));
	await fireEvent.input(screen.getByLabelText('New statement'), { target: { value: 'authoritative;' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[0].body).toEqual({ statement: 'authoritative;' });
});

it('section limits the name picker to that section; after renders per row', async () => {
	render(StatementsEditor, props({ section: 'leases', heading: 'Settings', statements: [{ keyword: 'default-lease-time', name: 'default-lease-time', value: '600', text: 'default-lease-time 600;' }], after: afterSnippet }));
	expect(screen.getByRole('heading', { name: 'Settings' })).toBeVisible();
	expect(screen.getByText('after:default-lease-time')).toBeVisible();
	await fireEvent.click(screen.getByRole('button', { name: '+ statement' }));
	const opts = [...document.querySelectorAll('#statement-params option')].map((o) => (o as HTMLOptionElement).value);
	expect(opts).toContain('default-lease-time');
	expect(opts).not.toContain('ddns-hostname');
});

it('a block step is not theirs', () => {
	const op = { method: 'POST' as const, path: '/v1/global/blocks', body: {} };
	render(StatementsEditor, props({ step: { n: 0, op, form: '/config/global/blocks?edit=block' } }));
	expect(screen.queryByRole('button', { name: 'Update step' })).toBeNull();
});
