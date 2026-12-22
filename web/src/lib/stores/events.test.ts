import { get } from 'svelte/store';
import { beforeEach, expect, it, vi } from 'vitest';

const GET = vi.fn();
vi.mock('../api/client', () => ({ api: { GET: (...a: unknown[]) => GET(...a) }, problemOf: () => ({ title: 'bad' }) }));
import { leaveEvents, dismissDdns, ddns, events, eventsError, gapNotice, loadEvents, loadMore, nextCursor, onDhcpEvent, refetchEvents, reloadEvents, resetEvents, syncDdns } from './events';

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
const page = (items: unknown[], next = '') => ({ data: { items, next, subscriber: {} }, response: { ok: true }, error: undefined });

beforeEach(() => {
	GET.mockReset();
	resetEvents();
});

it('loadEvents builds the query: types repeat, ip, mac, limit 100', async () => {
	GET.mockResolvedValue(page([ev(2), ev(1)]));
	await loadEvents({ types: ['dhcpack', 'decline'], ip: '10.0.0.1', mac: 'aa:bb' });
	expect(GET).toHaveBeenCalledWith('/v1/dhcp-events', { params: { query: { type: ['dhcpack', 'decline'], ip: '10.0.0.1', mac: 'aa:bb', limit: 100 } } });
	expect(get(events).map((e) => e.id)).toEqual(['e2', 'e1']);
});

it('empty filter fields are left out of the query', async () => {
	GET.mockResolvedValue(page([]));
	await loadEvents({ types: [], ip: '', mac: '' });
	expect(GET).toHaveBeenCalledWith('/v1/dhcp-events', { params: { query: { limit: 100 } } });
});

it('loadMore uses next and appends; no next, no call', async () => {
	GET.mockResolvedValueOnce(page([ev(3), ev(2)], 'cur1'));
	await loadEvents({ types: [], ip: '', mac: '' });
	expect(get(nextCursor)).toBe('cur1');
	GET.mockResolvedValueOnce(page([ev(1)]));
	await loadMore();
	expect(GET).toHaveBeenLastCalledWith('/v1/dhcp-events', { params: { query: { limit: 100, before: 'cur1' } } });
	expect(get(events).map((e) => e.id)).toEqual(['e3', 'e2', 'e1']);
	expect(get(nextCursor)).toBe('');
	await loadMore();
	expect(GET).toHaveBeenCalledTimes(2);
});

it('a live event is prepended once; SSE plus reload gives no duplicate', async () => {
	GET.mockResolvedValue(page([ev(2), ev(1)]));
	await loadEvents({ types: [], ip: '', mac: '' });
	onDhcpEvent(ev(3) as never);
	onDhcpEvent(ev(3) as never);
	expect(get(events).map((e) => e.id)).toEqual(['e3', 'e2', 'e1']);
	GET.mockResolvedValue(page([ev(3), ev(2), ev(1)]));
	await reloadEvents();
	expect(get(events).map((e) => e.id)).toEqual(['e3', 'e2', 'e1']);
	// an event missed while disconnected arrives with the reload
	GET.mockResolvedValue(page([ev(5), ev(4), ev(3)]));
	await reloadEvents();
	expect(get(events).map((e) => e.id)).toEqual(['e5', 'e4', 'e3', 'e2', 'e1']);
});

it('reloadEvents does nothing until a page was loaded', async () => {
	await reloadEvents();
	expect(GET).not.toHaveBeenCalled();
});

it('live events the filter excludes are not added', async () => {
	GET.mockResolvedValue(page([]));
	await loadEvents({ types: ['decline'], ip: '10.0.0.9', mac: '' });
	onDhcpEvent(ev(4, { type: 'decline', ip: '10.0.0.99' }) as never);
	expect(get(events)).toEqual([]);
	onDhcpEvent(ev(1) as never);
	onDhcpEvent(ev(2, { type: 'decline', ip: '10.0.0.8' }) as never);
	expect(get(events)).toEqual([]);
	onDhcpEvent(ev(3, { type: 'decline', ip: '10.0.0.9' }) as never);
	expect(get(events).map((e) => e.id)).toEqual(['e3']);
});

it('a failed load keeps the rows and sets the error', async () => {
	GET.mockResolvedValue({ data: undefined, response: { ok: false }, error: {} });
	await loadEvents({ types: [], ip: '', mac: '' });
	const { eventsError } = await import('./events');
	expect(get(eventsError)).toEqual({ title: 'bad' });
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

it('loading a page does not raise the ddns band', async () => {
	GET.mockResolvedValue(page([ev(1, { type: 'ddns-failure' })]));
	await loadEvents({ types: [], ip: '', mac: '' });
	expect(get(ddns)).toBeNull();
});

it('mac filter is exact, as on the server: a partial mac does not match', async () => {
	GET.mockResolvedValue(page([]));
	await loadEvents({ types: [], ip: '', mac: 'aa:bb' });
	onDhcpEvent(ev(1) as never);
	expect(get(events)).toEqual([]);
	await loadEvents({ types: [], ip: '', mac: 'aa:bb:cc:dd:ee:02' });
	onDhcpEvent(ev(2) as never);
	expect(get(events).map((e) => e.id)).toEqual(['e2']);
});

it('a response to an older loadEvents is ignored', async () => {
	let first!: (v: unknown) => void;
	GET.mockReturnValueOnce(new Promise((r) => (first = r)));
	const a = loadEvents({ types: ['decline'], ip: '', mac: '' });
	GET.mockResolvedValueOnce(page([ev(2)]));
	await loadEvents({ types: [], ip: '', mac: '' });
	first(page([ev(1)], 'stale'));
	await a;
	expect(get(events).map((e) => e.id)).toEqual(['e2']);
	expect(get(nextCursor)).toBe('');
});

it('a loadMore answer for an older filter is ignored', async () => {
	GET.mockResolvedValueOnce(page([ev(3)], 'c'));
	await loadEvents({ types: [], ip: '', mac: '' });
	let more!: (v: unknown) => void;
	GET.mockReturnValueOnce(new Promise((r) => (more = r)));
	const m = loadMore();
	GET.mockResolvedValueOnce(page([ev(9)]));
	await loadEvents({ types: ['decline'], ip: '', mac: '' });
	more(page([ev(1)], 'x'));
	await m;
	expect(get(events).map((e) => e.id)).toEqual(['e9']);
});

it('reconnect with a page entirely newer than what is held shows the gap notice; reload clears it', async () => {
	GET.mockResolvedValueOnce(page([ev(2), ev(1)]));
	await loadEvents({ types: [], ip: '', mac: '' });
	GET.mockResolvedValueOnce(page([ev(5), ev(4), ev(3)], 'c'));
	await reloadEvents();
	expect(get(gapNotice)).toBe(true);
	GET.mockResolvedValueOnce(page([ev(5), ev(4)]));
	await loadEvents({ types: [], ip: '', mac: '' });
	expect(get(gapNotice)).toBe(false);
});

it('reconnect with an overlapping page shows no notice', async () => {
	GET.mockResolvedValueOnce(page([ev(2), ev(1)]));
	await loadEvents({ types: [], ip: '', mac: '' });
	GET.mockResolvedValueOnce(page([ev(3), ev(2)]));
	await reloadEvents();
	expect(get(gapNotice)).toBe(false);
});

it('a network failure sets eventsError, in all three reads, with no unhandled rejection', async () => {
	GET.mockRejectedValueOnce(new TypeError('Failed to fetch'));
	await loadEvents({ types: [], ip: '', mac: '' });
	expect(get(eventsError)?.title).toBeTruthy();
	GET.mockResolvedValueOnce(page([ev(3)], 'cur1'));
	await loadEvents({ types: [], ip: '', mac: '' });
	expect(get(eventsError)).toBeNull();
	GET.mockRejectedValueOnce(new TypeError('Failed to fetch'));
	await loadMore();
	expect(get(eventsError)?.title).toBeTruthy();
	eventsError.set(null);
	GET.mockRejectedValueOnce(new TypeError('Failed to fetch'));
	await reloadEvents();
	expect(get(eventsError)?.title).toBeTruthy();
});

it('a stale network failure does not set eventsError', async () => {
	let fail: (e: unknown) => void = () => {};
	GET.mockReturnValueOnce(new Promise((_, rej) => (fail = rej)));
	const first = loadEvents({ types: [], ip: '', mac: '' });
	GET.mockResolvedValueOnce(page([ev(1)]));
	await loadEvents({ types: ['decline'], ip: '', mac: '' });
	fail(new TypeError('Failed to fetch'));
	await first;
	expect(get(eventsError)).toBeNull();
});

it('the MAC filter ignores case, in the query and for live events', async () => {
	GET.mockResolvedValue(page([]));
	await loadEvents({ types: [], ip: '', mac: 'AA:BB:CC:00:00:01' });
	expect(GET).toHaveBeenCalledWith('/v1/dhcp-events', { params: { query: { mac: 'aa:bb:cc:00:00:01', limit: 100 } } });
	onDhcpEvent(ev(1, { mac: 'aa:bb:cc:00:00:01' }) as never);
	expect(get(events).map((e) => e.id)).toEqual(['e1']);
	onDhcpEvent(ev(2, { mac: 'aa:bb:cc:00:00:02' }) as never);
	expect(get(events).map((e) => e.id)).toEqual(['e1']);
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

it('a full page ending exactly at the time of the newest held row, without it, shows the notice', async () => {
	GET.mockResolvedValueOnce(page([ev(2), ev(1)]));
	await loadEvents({ types: [], ip: '', mac: '' });
	GET.mockResolvedValueOnce(page([ev(9), ev(8, { time: ev(2).time })], 'c'));
	await reloadEvents();
	expect(get(gapNotice)).toBe(true);
});

it('a page with everything there is shows no notice', async () => {
	GET.mockResolvedValueOnce(page([ev(2), ev(1)]));
	await loadEvents({ types: [], ip: '', mac: '' });
	GET.mockResolvedValueOnce(page([ev(5), ev(4), ev(3)], ''));
	await reloadEvents();
	expect(get(gapNotice)).toBe(false);
});

it('live events after leaveEvents are not collected, the DNS band still counts', async () => {
	GET.mockResolvedValueOnce(page([ev(1)]));
	await loadEvents({ types: [], ip: '', mac: '' });
	leaveEvents();
	expect(get(events)).toEqual([]);
	onDhcpEvent(ev(2) as never);
	onDhcpEvent(ev(3, { type: 'ddns-failure' }) as never);
	expect(get(events)).toEqual([]);
	expect(get(ddns)?.count).toBe(1);
});

it('a reloadEvents answer after a filter change is dropped', async () => {
	GET.mockResolvedValueOnce(page([ev(1)]));
	await loadEvents({ types: [], ip: '', mac: '' });
	let release!: (v: unknown) => void;
	GET.mockReturnValueOnce(new Promise((r) => (release = r)));
	const reload = reloadEvents();
	GET.mockResolvedValueOnce(page([ev(7)]));
	await loadEvents({ types: [], ip: '10.0.0.7', mac: '' });
	release(page([ev(9)]));
	await reload;
	expect(get(events).map((e) => e.id)).toEqual(['e7']);
});

it('leaveEvents clears the read error', async () => {
	GET.mockResolvedValueOnce({ data: undefined, response: { status: 500 }, error: {} });
	await loadEvents({ types: [], ip: '', mac: '' });
	expect(get(eventsError)).not.toBeNull();
	leaveEvents();
	expect(get(eventsError)).toBeNull();
});

it('refetchEvents leaves no hole: rows older than the page go, newer live ones stay, load more goes on from the page', async () => {
	GET.mockResolvedValueOnce(page([ev(2), ev(1)], 'old'));
	await loadEvents({ types: [], ip: '', mac: '' });
	onDhcpEvent(ev(8) as never); // delivered after the skipped 3 to 7
	let answer: (v: unknown) => void = () => {};
	GET.mockReturnValueOnce(new Promise((r) => (answer = r)));
	const done = refetchEvents();
	onDhcpEvent(ev(9) as never); // arrives while the page is read
	answer(page([ev(8), ev(7), ev(6)], 'c6'));
	await done;
	expect(get(events).map((e) => e.id)).toEqual(['e9', 'e8', 'e7', 'e6']);
	expect(get(nextCursor)).toBe('c6');
	expect(get(gapNotice)).toBe(false);
});

it('refetchEvents drops an older load-more answer and does nothing before a page was loaded', async () => {
	await refetchEvents();
	expect(GET).not.toHaveBeenCalled();
	GET.mockResolvedValueOnce(page([ev(5)], 'c5'));
	await loadEvents({ types: [], ip: '', mac: '' });
	let more: (v: unknown) => void = () => {};
	GET.mockReturnValueOnce(new Promise((r) => (more = r)));
	const older = loadMore();
	GET.mockResolvedValueOnce(page([ev(9), ev(8)], 'c8'));
	await refetchEvents();
	more(page([ev(4)], 'c4'));
	await older;
	expect(get(events).map((e) => e.id)).toEqual(['e9', 'e8']);
	expect(get(nextCursor)).toBe('c8');
});

it('refetchEvents keeps the rows and reports when the read fails', async () => {
	GET.mockResolvedValueOnce(page([ev(1)]));
	await loadEvents({ types: [], ip: '', mac: '' });
	GET.mockRejectedValueOnce(new Error('down'));
	await refetchEvents();
	expect(get(events).map((e) => e.id)).toEqual(['e1']);
	expect(get(eventsError)).not.toBeNull();
	expect(get(gapNotice)).toBe(true);
});

/** later returns a promise for GET and its answer function. */
const later = () => {
	let answer: (v: unknown) => void = () => {};
	GET.mockReturnValueOnce(new Promise((r) => (answer = r)));
	return (v: unknown) => answer(v);
};

it('refetchEvents during a filter load reads that filter again and keeps no row of the old one', async () => {
	GET.mockResolvedValueOnce(page([ev(9), ev(8)]));
	await loadEvents({ types: [], ip: '', mac: '' });
	const first = later();
	const load = loadEvents({ types: ['decline'], ip: '', mac: '' });
	GET.mockResolvedValueOnce(page([ev(3, { type: 'decline' })]));
	await refetchEvents();
	first(page([ev(2, { type: 'decline' })]));
	await load;
	expect(get(events).map((e) => e.id)).toEqual(['e3']);
	expect(GET.mock.calls[2][1].params.query.type).toEqual(['decline']);
});

it('load more pressed during a refetch, answered after it, is dropped', async () => {
	GET.mockResolvedValueOnce(page([ev(5), ev(4)], 'c4'));
	await loadEvents({ types: [], ip: '', mac: '' });
	const top = later();
	const refetch = refetchEvents();
	const deep = later();
	const more = loadMore();
	top(page([ev(9), ev(8)], 'c8'));
	await refetch;
	deep(page([ev(3)], 'c3'));
	await more;
	expect(get(events).map((e) => e.id)).toEqual(['e9', 'e8']);
	expect(get(nextCursor)).toBe('c8');
});

it('a live row that arrives during a refetch stays, even when it is not the newest', async () => {
	GET.mockResolvedValueOnce(page([ev(1)]));
	await loadEvents({ types: [], ip: '', mac: '' });
	const top = later();
	const refetch = refetchEvents();
	onDhcpEvent(ev(7) as never);
	top(page([ev(9), ev(8)], 'c8'));
	await refetch;
	expect(get(events).map((e) => e.id)).toEqual(['e9', 'e8', 'e7']);
});
