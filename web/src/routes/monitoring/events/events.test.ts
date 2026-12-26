import { fireEvent, render, screen } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import { goto } from '$app/navigation';
import { page as pg } from '../../../lib/testing-page.svelte';
import Page from './+page.svelte';
import { eventsDropped, onDhcpEvent, resetEvents, resyncEvents } from '../../../lib/stores/events';

const ev = (n: number, over: Record<string, unknown> = {}) => ({
	seq: n, id: `e${n}`, type: 'dhcpack', time: new Date(Date.UTC(2026, 11, 10, 10, 0, n)).toISOString(), source: 'log',
	ip: '10.0.0.' + n, mac: 'aa:bb:cc:dd:ee:0' + n, name: 'host' + n, line: 'DHCPACK line ' + n, detail: {}, received_at: '', ...over
});
let urls: URL[] = [];
let all: ReturnType<typeof ev>[] = [];
function stub(rows: ReturnType<typeof ev>[]) {
	all = rows;
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		urls.push(u);
		const offset = Number(u.searchParams.get('offset') ?? 0);
		const limit = Number(u.searchParams.get('limit'));
		return Response.json({ items: all.slice(offset, offset + limit), next: '', subscriber: {}, page: { total: all.length } });
	});
}
beforeEach(() => {
	urls = [];
	resetEvents();
	pg.url = new URL('http://x/monitoring/events');
	vi.mocked(goto).mockReset();
	vi.mocked(goto).mockImplementation(async (to) => {
		pg.url = new URL(String(to), pg.url);
	});
});
const names = () => [...document.querySelectorAll('tbody tr td:nth-child(5)')].map((e) => e.textContent);
const box = (label: string) => screen.getByLabelText(label) as HTMLInputElement;

it('lists rows with type, ip, mac, name and line, a page at a time', async () => {
	stub([ev(1)]);
	render(Page);
	expect(await screen.findByText('host1')).toBeInTheDocument();
	expect(screen.getByText('10.0.0.1')).toBeInTheDocument();
	expect(screen.getByText('aa:bb:cc:dd:ee:01')).toBeInTheDocument();
	expect(screen.getByText('DHCPACK line 1')).toBeInTheDocument();
	expect(screen.getByText('1–1 of 1')).toBeInTheDocument();
	expect(urls[0].searchParams.get('limit')).toBe('25');
	expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
});

it('gap rows show their start to end and reason', async () => {
	stub([ev(1, { type: 'gap', line: '', detail: { start: '2026-12-10T09:00:00Z', end: '2026-12-10T09:05:00Z', reason: 'helper restarted' } })]);
	render(Page);
	expect(await screen.findByText(/helper restarted/)).toBeInTheDocument();
	expect(screen.getByText(/→/)).toBeInTheDocument();
});

it('Apply puts the filters in the address, from page 1, and sends the mac in lower case', async () => {
	pg.url = new URL('http://x/monitoring/events?offset=10&limit=10');
	stub(Array.from({ length: 12 }, (_, i) => ev(12 - i)));
	render(Page);
	await screen.findByText('host1');
	await fireEvent.click(box('decline'));
	await fireEvent.input(box('IP'), { target: { value: ' 10.0.0.7 ' } });
	await fireEvent.input(box('MAC'), { target: { value: 'AA:BB' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	await vi.waitFor(() => expect(urls).toHaveLength(2));
	expect(pg.url.search).toBe('?type=decline&ip=10.0.0.7&mac=AA%3ABB&limit=10');
	expect(urls[1].searchParams.getAll('type')).toEqual(['decline']);
	expect(urls[1].searchParams.get('ip')).toBe('10.0.0.7');
	expect(urls[1].searchParams.get('mac')).toBe('aa:bb');
	expect(urls[1].searchParams.has('offset')).toBe(false);
});

it('the inputs are filled from the address and follow it; unknown types are dropped', async () => {
	pg.url = new URL('http://x/monitoring/events?type=decline,nonsense,abandoned&ip=10.0.0.7&mac=aa:bb');
	stub([]);
	render(Page);
	await vi.waitFor(() => expect(box('IP').value).toBe('10.0.0.7'));
	expect(box('MAC').value).toBe('aa:bb');
	expect(box('decline').checked).toBe(true);
	expect(box('abandoned').checked).toBe(true);
	expect(urls[0].searchParams.getAll('type')).toEqual(['decline', 'abandoned']);
	pg.url = new URL('http://x/monitoring/events');
	await vi.waitFor(() => expect(box('IP').value).toBe(''));
	expect(box('MAC').value).toBe('');
	expect(box('decline').checked).toBe(false);
});

it('what is typed stays when only the page changes', async () => {
	pg.url = new URL('http://x/monitoring/events?limit=10');
	stub(Array.from({ length: 12 }, (_, i) => ev(12 - i)));
	render(Page);
	await screen.findByText('host12');
	await fireEvent.input(box('IP'), { target: { value: '10.0' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	await screen.findByText('host1');
	expect(box('IP').value).toBe('10.0');
});

it('page 1 takes a live event at the top and keeps the page size', async () => {
	pg.url = new URL('http://x/monitoring/events?limit=2');
	stub([ev(2), ev(1)]);
	render(Page);
	await screen.findByText('host1');
	onDhcpEvent(ev(3) as never);
	await vi.waitFor(() => expect(names()).toEqual(['host3', 'host2']));
	expect(screen.getByText('1–2 of 3')).toBeInTheDocument();
});

it('a later page stands still, says "1 new" and goes to page 1 with the filters', async () => {
	pg.url = new URL('http://x/monitoring/events?type=dhcpack&offset=2&limit=2');
	stub([ev(3), ev(2), ev(1)]);
	render(Page);
	await vi.waitFor(() => expect(names()).toEqual(['host1']));
	onDhcpEvent(ev(4) as never);
	expect(await screen.findByText('1 new')).toBeInTheDocument();
	expect(names()).toEqual(['host1']);
	await fireEvent.click(screen.getByRole('button', { name: 'Go to the newest' }));
	expect(pg.url.search).toBe('?type=dhcpack&limit=2');
});

it('a live event the applied filter does not match changes nothing, whatever is typed', async () => {
	pg.url = new URL('http://x/monitoring/events?ip=10.0.0.1');
	stub([ev(1)]);
	render(Page);
	await screen.findByText('host1');
	await fireEvent.input(box('IP'), { target: { value: '' } });
	onDhcpEvent(ev(2) as never);
	onDhcpEvent(ev(3, { ip: '10.0.0.1' }) as never);
	await vi.waitFor(() => expect(names()).toEqual(['host3', 'host1']));
	expect(screen.getByText('1–2 of 2')).toBeInTheDocument();
});

it('a resync reads page 1 again', async () => {
	stub([ev(1)]);
	render(Page);
	await screen.findByText('host1');
	all = [ev(2), ev(1)];
	resyncEvents();
	await vi.waitFor(() => expect(names()).toEqual(['host2', 'host1']));
});

it('the dropped count goes back to 0 when the page is opened', async () => {
	eventsDropped.set(3);
	stub([]);
	render(Page);
	expect(get(eventsDropped)).toBe(0);
	eventsDropped.set(2);
	expect(await screen.findByText(/2 live events could not be read/)).toBeInTheDocument();
});

it('shows an error', async () => {
	vi.stubGlobal('fetch', async () => Response.json({ title: 'Bad things', status: 500 }, { status: 500 }));
	render(Page);
	expect(await screen.findByText(/Bad things/)).toBeInTheDocument();
});

it('offers the stream-hung type and shows the line of such a row', async () => {
	const line = 'the dhcpd log stream had stopped delivering; last delivery unknown; reopened';
	stub([ev(1, { type: 'stream-hung', ip: '', mac: '', name: '', line })]);
	render(Page);
	expect(await screen.findByText(line)).toBeInTheDocument();
	expect(screen.getByLabelText('stream-hung')).toBeInTheDocument();
});
