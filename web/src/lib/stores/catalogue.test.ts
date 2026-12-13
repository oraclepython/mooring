import { afterEach, expect, it, vi } from 'vitest';
import { optionFull, options, parameters, resetCatalogue } from './catalogue';

afterEach(() => {
	vi.unstubAllGlobals();
	resetCatalogue();
});
const param = { name: 'default-lease-time', kind: 'parameter', type: { kind: 'duration' }, allowed: [], no_effect: [], repeatable: false, inherited: true, expression: false, meaning: '', sample: '' };

it('parameters are cached per scope', async () => {
	const f = vi.fn(async () => Response.json({ parameters: [param], page: {} }));
	vi.stubGlobal('fetch', f);
	const a = await parameters('subnet');
	const b = await parameters('subnet');
	expect(a[0].name).toBe('default-lease-time');
	expect(b).toEqual(a);
	expect(f).toHaveBeenCalledTimes(1);
	await parameters('host');
	expect(f).toHaveBeenCalledTimes(2);
});
it('a failed fetch is retried on the next call', async () => {
	const f = vi.fn().mockResolvedValueOnce(new Response(null, { status: 500 })).mockResolvedValue(Response.json({ parameters: [param], page: {} }));
	vi.stubGlobal('fetch', f);
	await expect(parameters('global')).rejects.toBeTruthy();
	expect((await parameters('global')).length).toBe(1);
	expect(f).toHaveBeenCalledTimes(2);
});
it('options are not cached', async () => {
	const f = vi.fn(async () => Response.json({ options: [], page: {} }));
	vi.stubGlobal('fetch', f);
	await options('host');
	await options('host');
	expect(f).toHaveBeenCalledTimes(2);
});
it('optionFull omits the dhcp space', () => {
	expect(optionFull({ space: 'dhcp', name: 'routers' } as never)).toBe('routers');
	expect(optionFull({ space: 'vendor', name: 'x' } as never)).toBe('vendor.x');
});
