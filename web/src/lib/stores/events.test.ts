import { get } from 'svelte/store';
import { beforeEach, expect, it, vi } from 'vitest';

const GET = vi.fn();
vi.mock('../api/client', () => ({ api: { GET: (...a: unknown[]) => GET(...a) }, problemOf: () => ({ title: 'bad' }) }));
import { dismissDdns, ddns, matches, onDhcpEvent, onEvent, onEventsResync, resetEvents, resyncEvents, syncDdns } from './events';

const ev = (n: number, over: Record<string, unknown> = {}) => ({
	seq: n,
	id: `e${n}`,
	type: 'dhcpack',
	time: new Date(Date.UTC(2026, 11, 10, 10, 0, n)).toISOString(),
	source: 'log',
	ip: '10.0.0.' + n,
	mac: 'aa:bb:cc:dd:ee:0' + n,
	name: 'h' + n,
	line: 'l',
	detail: {},
	received_at: '',
	...over
});
const page = (items: unknown[]) => ({ data: { items }, response: { ok: true }, error: undefined });

beforeEach(() => {
	GET.mockReset();
	resetEvents();
});

it('onEvent gets every live event until it is stopped', () => {
	const f = vi.fn();
	const off = onEvent(f);
	onDhcpEvent(ev(1) as never);
	off();
	onDhcpEvent(ev(2) as never);
	expect(f.mock.calls.map((c) => c[0].id)).toEqual(['e1']);
});

it('resyncEvents calls the resync listeners until they are stopped', () => {
	const f = vi.fn();
	const off = onEventsResync(f);
	resyncEvents();
	off();
	resyncEvents();
	expect(f).toHaveBeenCalledTimes(1);
});

it('matches: types, exact ip, exact mac whatever its case', () => {
	const e = ev(1, { mac: 'aa:bb:cc:00:00:01' }) as never;
	expect(matches({ types: [], ip: '', mac: '' }, e)).toBe(true);
	expect(matches({ types: ['decline'], ip: '', mac: '' }, e)).toBe(false);
	expect(matches({ types: ['dhcpack'], ip: '10.0.0.1', mac: ' AA:BB:CC:00:00:01 ' }, e)).toBe(true);
	expect(matches({ types: [], ip: '10.0.0.9', mac: '' }, e)).toBe(false);
	expect(matches({ types: [], ip: '', mac: 'aa:bb' }, e)).toBe(false);
});

it('a burst of 5 ddns-failures is one count of 5, whatever the filter; dismiss resets it', () => {
	for (let i = 1; i <= 5; i++) onDhcpEvent(ev(i, { type: 'ddns-failure', name: 'web' + i }) as never);
	expect(get(ddns)?.count).toBe(5);
	expect(get(ddns)?.latest.id).toBe('e5');
	onDhcpEvent(ev(5, { type: 'ddns-failure' }) as never);
	expect(get(ddns)?.count).toBe(5);
	dismissDdns();
	expect(get(ddns)).toBeNull();
	onDhcpEvent(ev(6, { type: 'ddns-failure' }) as never);
	expect(get(ddns)?.count).toBe(1);
});

const f = (n: number) => ev(n, { type: 'ddns-failure' });

it('the first syncDdns raises nothing; a later one counts only new failures', async () => {
	GET.mockResolvedValueOnce(page([f(1)]));
	await syncDdns();
	expect(get(ddns)).toBeNull();
	GET.mockResolvedValueOnce(page([f(3), f(2), f(1)]));
	await syncDdns();
	expect(get(ddns)?.count).toBe(2);
	expect(get(ddns)?.latest.id).toBe('e3');
});

it('a failure seen live is not counted again by syncDdns', async () => {
	GET.mockResolvedValueOnce(page([]));
	await syncDdns();
	onDhcpEvent(f(1) as never);
	GET.mockResolvedValueOnce(page([f(1)]));
	await syncDdns();
	expect(get(ddns)?.count).toBe(1);
});

it('dismissed failures stay dismissed', async () => {
	GET.mockResolvedValueOnce(page([]));
	await syncDdns();
	onDhcpEvent(f(1) as never);
	dismissDdns();
	GET.mockResolvedValueOnce(page([f(1)]));
	await syncDdns();
	expect(get(ddns)).toBeNull();
});

it('a failed first read leaves the baseline to the next one', async () => {
	GET.mockRejectedValueOnce(new Error('down'));
	await syncDdns();
	GET.mockResolvedValueOnce(page([f(1)]));
	await syncDdns();
	expect(get(ddns)).toBeNull();
});
