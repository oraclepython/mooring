import { fireEvent, render, screen } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { checked, stubCheck } from '../testing';
import { afterEach, beforeEach, expect, it , vi } from 'vitest';
import { batch, clear, queue } from '../stores/batch';
import OptionsEditor from './OptionsEditor.svelte';
import { createRawSnippet } from 'svelte';
const afterSnippet = createRawSnippet((o: () => { name?: string }) => ({ render: () => `<span>after:${o().name}</span>` }));

vi.mock('../stores/catalogue', async (orig) => ({
	...(await orig<typeof import('../stores/catalogue')>()),
	options: async () => [
		{ space: 'dhcp', name: 'domain-name-servers', code: 6, format: '', type: { kind: 'list', of: { kind: 'ipv4' } }, source: 'builtin', meaning: '', no_effect: [], section: 'other' },
		{ space: 'dhcp', name: 'time-offset', code: 2, format: '', type: { kind: 'int', bits: 32 }, source: 'builtin', meaning: '', no_effect: ['host'], section: 'leases' }
	]
}));

beforeEach(() => {
	clear();
	stubCheck();
});
afterEach(() => vi.unstubAllGlobals());
const optionOp = (kind: 'set' | 'delete', name: string, body?: { value?: string; items?: string[]; op?: string }) => ({
	method: (kind === 'set' ? 'PUT' : 'DELETE') as 'PUT' | 'DELETE',
	path: `/v1/x/options/${name}`,
	body: kind === 'set' ? body : undefined
});
const props = (extra = {}) => ({ scope: 'subnet' as const, options: [], onset: async () => null, ondelete: async () => null, onreload: () => {}, onqueue: optionOp, ...extra });

it('an empty name disables Apply and Add to batch', async () => {
	render(OptionsEditor, props());
	await fireEvent.click(screen.getByRole('button', { name: '+ option' }));
	expect(screen.getByRole('button', { name: 'Apply to draft' })).toBeDisabled();
	expect(screen.getByRole('button', { name: 'Add to batch' })).toBeDisabled();
	await fireEvent.input(screen.getByLabelText('New option name'), { target: { value: '   ' } });
	expect(screen.getByRole('button', { name: 'Add to batch' })).toBeDisabled();
});

it('a new option sends the trimmed name and a chosen op; option is the default and is not sent', async () => {
	const sets: unknown[][] = [];
	render(OptionsEditor, props({ onset: async (...a: unknown[]) => { sets.push(a); return null; } }));
	await fireEvent.click(screen.getByRole('button', { name: '+ option' }));
	await fireEvent.input(screen.getByLabelText('New option name'), { target: { value: ' routers ' } });
	await fireEvent.input(screen.getByLabelText('New option value'), { target: { value: '10.0.0.1' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[0]).toMatchObject({ path: '/v1/x/options/routers', body: { value: '10.0.0.1' } });
	expect('op' in (get(batch)[0].body as object)).toBe(false);
	await fireEvent.change(screen.getByLabelText('Op of new option'), { target: { value: 'supersede' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(sets[0]).toEqual(['routers', { value: '10.0.0.1', op: 'supersede' }]);
});

it('an existing option shows its op and edit can change it', async () => {
	render(OptionsEditor, props({ options: [{ name: 'routers', op: 'default', value: '1.1.1.1' }] }));
	await fireEvent.click(screen.getByRole('button', { name: 'Edit routers' }));
	expect((screen.getByLabelText('Op of routers') as HTMLSelectElement).value).toBe('default');
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect((get(batch)[0].body as any).op).toBe('default');
});

it('a list option queues items and no value', async () => {
	render(OptionsEditor, props());
	await fireEvent.click(screen.getByRole('button', { name: '+ option' }));
	await fireEvent.input(screen.getByLabelText('New option name'), { target: { value: 'domain-name-servers' } });
	await fireEvent.input(await screen.findByLabelText('New option value 1'), { target: { value: '10.0.0.1' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add item to New option value' }));
	await fireEvent.input(screen.getByLabelText('New option value 2'), { target: { value: '10.0.0.2' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	const body = get(batch)[0].body as Record<string, unknown>;
	expect(body.items).toEqual(['10.0.0.1', '10.0.0.2']);
	expect('value' in body).toBe(false);
});

it('an unknown name queues a value', async () => {
	render(OptionsEditor, props());
	await fireEvent.click(screen.getByRole('button', { name: '+ option' }));
	await fireEvent.input(screen.getByLabelText('New option name'), { target: { value: 'mystery' } });
	await fireEvent.input(screen.getByLabelText('New option value'), { target: { value: 'x' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[0].body).toEqual({ value: 'x' });
});

it('a no_effect scope shows a note', async () => {
	render(OptionsEditor, props({ scope: 'host' }));
	await fireEvent.click(screen.getByRole('button', { name: '+ option' }));
	await fireEvent.input(screen.getByLabelText('New option name'), { target: { value: 'time-offset' } });
	expect(await screen.findByText('no effect in a host')).toBeInTheDocument();
});

it('an expression option is edited as text whatever its catalogue type', async () => {
	render(OptionsEditor, props({ options: [{ name: 'time-offset', op: 'option', value: '= encode-int(600, 32)', expression: true }] }));
	await fireEvent.click(screen.getByRole('button', { name: 'Edit time-offset' }));
	const input = (await screen.findByLabelText('Value of time-offset')) as HTMLInputElement;
	expect(input.tagName).toBe('INPUT');
	expect(input.type).toBe('text');
	expect(input.value).toBe('= encode-int(600, 32)');
	await fireEvent.input(input, { target: { value: '= encode-int(700, 32)' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect(get(batch)[0].body).toEqual({ value: '= encode-int(700, 32)' });
});

it('section limits the name picker; after and heading render', async () => {
	render(OptionsEditor, props({ section: 'leases', heading: 'Opts', options: [{ name: 'routers', op: 'option', value: '1' }], after: afterSnippet }));
	expect(screen.getByRole('heading', { name: 'Opts' })).toBeVisible();
	expect(screen.getByText('after:routers')).toBeVisible();
	await fireEvent.click(screen.getByRole('button', { name: '+ option' }));
	const opts = [...document.querySelectorAll('#option-names option')].map((o) => (o as HTMLOptionElement).value);
	expect(opts).toContain('time-offset');
	expect(opts).not.toContain('domain-name-servers');
});

it('a block step is not theirs', () => {
	const op = { method: 'POST' as const, path: '/v1/global/blocks', body: {} };
	render(OptionsEditor, props({ step: { n: 0, op, form: '/config/global/blocks?edit=block' } }));
	expect(screen.queryByRole('button', { name: 'Update step' })).toBeNull();
});
