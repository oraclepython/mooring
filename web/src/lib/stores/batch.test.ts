import { get } from 'svelte/store';
import { beforeEach, expect, it, vi } from 'vitest';

beforeEach(() => {
	localStorage.clear();
	vi.resetModules();
});

const A = { method: 'POST', path: '/v1/a', body: { x: 1 } } as const;
const B = { method: 'DELETE', path: '/v1/b' } as const;
const C = { method: 'PUT', path: '/v1/c', body: 'c' } as const;

it('persists to localStorage and restores on load', async () => {
	let m = await import('./batch');
	m.queue({ ...A });
	m.queue({ ...B });
	expect(JSON.parse(localStorage.getItem('mooring-batch-v2')!)).toEqual([A, B]);
	vi.resetModules();
	m = await import('./batch');
	expect(get(m.batch)).toEqual([A, B]);
});

it('corrupt stored JSON starts empty and does not throw', async () => {
	localStorage.setItem('mooring-batch-v2', '{not json');
	const m = await import('./batch');
	expect(get(m.batch)).toEqual([]);
	localStorage.setItem('mooring-batch-v2', '{"a":1}');
	vi.resetModules();
	expect(get((await import('./batch')).batch)).toEqual([]);
});

it('remove, move and clear', async () => {
	const m = await import('./batch');
	m.queue({ ...A });
	m.queue({ ...B });
	m.queue({ ...C });
	m.move(2, 0);
	expect(get(m.batch).map((o) => o.path)).toEqual(['/v1/c', '/v1/a', '/v1/b']);
	m.move(0, 9); // out of range: no change
	m.remove(1);
	expect(get(m.batch).map((o) => o.path)).toEqual(['/v1/c', '/v1/b']);
	m.clear();
	expect(get(m.batch)).toEqual([]);
	expect(JSON.parse(localStorage.getItem('mooring-batch-v2')!)).toEqual([]);
});

it('load keeps only well-shaped ops', async () => {
	localStorage.setItem('mooring-batch-v2', JSON.stringify([null, 1, {}, { method: 'GET', path: '/v1/x' }, { method: 'POST', path: '/x' }, { method: 'PUT', path: '/v1/ok', body: 1 }]));
	const m = await import('./batch');
	expect(get(m.batch)).toEqual([{ method: 'PUT', path: '/v1/ok', body: 1 }]);
	expect(JSON.parse(localStorage.getItem('mooring-batch-v2')!)).toEqual([{ method: 'PUT', path: '/v1/ok', body: 1 }]);
});

it('a storage event for mooring-batch-v2 reloads the store', async () => {
	const m = await import('./batch');
	m.queue({ ...A });
	localStorage.setItem('mooring-batch-v2', JSON.stringify([B, null]));
	window.dispatchEvent(new StorageEvent('storage', { key: 'mooring-batch-v2', newValue: localStorage.getItem('mooring-batch-v2') }));
	expect(get(m.batch)).toEqual([B]);
	window.dispatchEvent(new StorageEvent('storage', { key: 'other', newValue: '[]' }));
	expect(get(m.batch)).toEqual([B]);
});

it('form is persisted and restored; a non-string or /v1 form is dropped, the op kept', async () => {
	let m = await import('./batch');
	m.queue({ ...A, form: '/reservations/new' });
	expect(JSON.parse(localStorage.getItem('mooring-batch-v2')!)).toEqual([{ ...A, form: '/reservations/new' }]);
	vi.resetModules();
	m = await import('./batch');
	expect(get(m.batch)).toEqual([{ ...A, form: '/reservations/new' }]);
	localStorage.setItem(
		'mooring-batch-v2',
		JSON.stringify([{ ...A, form: 7 }, { ...A, form: '/v1/reservations' }, { ...A, form: 'reservations/new' }, { ...A, form: '/global?edit=statement' }])
	);
	vi.resetModules();
	m = await import('./batch');
	expect(get(m.batch)).toEqual([A, A, A, { ...A, form: '/global?edit=statement' }]);
	expect(Object.keys(get(m.batch)[0])).not.toContain('form');
});

it('replace puts the op at its index, keeping position and length', async () => {
	const m = await import('./batch');
	m.queue({ ...A });
	m.queue({ ...B });
	m.queue({ ...C });
	m.replace(1, { method: 'POST', path: '/v1/z', body: 2, form: '/x' });
	expect(get(m.batch)).toEqual([A, { method: 'POST', path: '/v1/z', body: 2, form: '/x' }, C]);
	m.replace(9, { ...A });
	expect(get(m.batch)).toHaveLength(3);
});

it('an old queue goes to legacy, its key is removed and the v2 key is used', async () => {
	localStorage.setItem('mooring-batch', JSON.stringify([A, B]));
	const m = await import('./batch');
	expect(get(m.legacy)).toEqual([A, B]);
	expect(localStorage.getItem('mooring-batch')).toBeNull();
	expect(get(m.batch)).toEqual([]);
	m.queue({ ...C });
	expect(JSON.parse(localStorage.getItem('mooring-batch-v2')!)).toEqual([C]);
	m.legacy.set([]);
	expect(get(m.legacy)).toEqual([]);
});

it('no old queue leaves legacy empty', async () => {
	const m = await import('./batch');
	expect(get(m.legacy)).toEqual([]);
});

it('a storage event never lets a key step keep its secret', async () => {
	const m = await import('./batch');
	const step = { method: 'POST', path: '/v1/keys', body: { id: 'k', name: 'k', secret: 'c2VjcmV0' } };
	window.dispatchEvent(new StorageEvent('storage', { key: 'mooring-batch-v2', newValue: JSON.stringify([step]) }));
	expect(get(m.batch)).toHaveLength(1);
	expect(JSON.stringify(get(m.batch))).not.toContain('c2VjcmV0');
});

it('a form that leads off the site is dropped', async () => {
	localStorage.setItem('mooring-batch-v2', JSON.stringify([{ ...A, form: '/\\evil.example/x' }, { ...A, form: '/\t/evil.example/x' }, { ...A, form: '/config/global/blocks?edit=block' }]));
	const m = await import('./batch');
	expect(get(m.batch)).toEqual([A, A, { ...A, form: '/config/global/blocks?edit=block' }]);
});
