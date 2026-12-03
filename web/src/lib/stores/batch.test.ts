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
	expect(JSON.parse(localStorage.getItem('mooring-batch')!)).toEqual([A, B]);
	vi.resetModules();
	m = await import('./batch');
	expect(get(m.batch)).toEqual([A, B]);
});

it('corrupt stored JSON starts empty and does not throw', async () => {
	localStorage.setItem('mooring-batch', '{not json');
	const m = await import('./batch');
	expect(get(m.batch)).toEqual([]);
	localStorage.setItem('mooring-batch', '{"a":1}');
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
	expect(JSON.parse(localStorage.getItem('mooring-batch')!)).toEqual([]);
});
