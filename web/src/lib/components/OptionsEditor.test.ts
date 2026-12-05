import { fireEvent, render, screen } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { checked, stubCheck } from '../testing';
import { afterEach, beforeEach, expect, it , vi } from 'vitest';
import { batch, clear, queue } from '../stores/batch';
import OptionsEditor from './OptionsEditor.svelte';

beforeEach(() => {
	clear();
	stubCheck();
});
afterEach(() => vi.unstubAllGlobals());
const optionOp = (kind: 'set' | 'delete', name: string, value?: string, op?: string) => ({
	method: (kind === 'set' ? 'PUT' : 'DELETE') as 'PUT' | 'DELETE',
	path: `/v1/x/options/${name}`,
	body: kind === 'set' ? { value, ...(op && op !== 'option' ? { op } : {}) } : undefined
});
const props = (extra = {}) => ({ options: [], onset: async () => null, ondelete: async () => null, onreload: () => {}, onqueue: optionOp, ...extra });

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
	expect(sets[0]).toEqual(['routers', '10.0.0.1', 'supersede']);
});

it('an existing option shows its op and edit can change it', async () => {
	render(OptionsEditor, props({ options: [{ name: 'routers', op: 'default', value: '1.1.1.1' }] }));
	await fireEvent.click(screen.getByRole('button', { name: 'Edit routers' }));
	expect((screen.getByLabelText('Op of routers') as HTMLSelectElement).value).toBe('default');
	await fireEvent.click(screen.getByRole('button', { name: 'Add to batch' }));
	await checked();
	expect((get(batch)[0].body as any).op).toBe('default');
});
