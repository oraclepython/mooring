import { fireEvent, render, screen } from '@testing-library/svelte';
import { beforeEach, expect, it, vi } from 'vitest';
import Page from './+page.svelte';
import { resetEvents } from '../../../lib/stores/events';

const ev = (n: number, over: Record<string, unknown> = {}) => ({
	seq: n, id: `e${n}`, type: 'dhcpack', time: new Date(Date.UTC(2026, 11, 10, 10, 0, n)).toISOString(), source: 'log',
	ip: '10.0.0.' + n, mac: 'aa:bb:cc:dd:ee:0' + n, name: 'host' + n, line: 'DHCPACK line ' + n, detail: {}, received_at: '', ...over
});
let urls: URL[] = [];
function stub(pages: Record<string, unknown>) {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		urls.push(u);
		const key = u.searchParams.get('before') ?? '';
		if (key === 'boom') return Response.json({ title: 'Bad things', status: 500 }, { status: 500 });
		return Response.json(pages[key] ?? { items: [], next: '', subscriber: {} });
	});
}
beforeEach(() => {
	urls = [];
	resetEvents();
});

it('lists rows with type, ip, mac, name and line', async () => {
	stub({ '': { items: [ev(1)], next: '' } });
	render(Page);
	expect(await screen.findByText('host1')).toBeInTheDocument();
	expect(screen.getByText('10.0.0.1')).toBeInTheDocument();
	expect(screen.getByText('aa:bb:cc:dd:ee:01')).toBeInTheDocument();
	expect(screen.getByText('DHCPACK line 1')).toBeInTheDocument();
	expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
});

it('gap rows show their start to end and reason', async () => {
	stub({ '': { items: [ev(1, { type: 'gap', line: '', detail: { start: '2026-12-10T09:00:00Z', end: '2026-12-10T09:05:00Z', reason: 'helper restarted' } })], next: '' } });
	render(Page);
	expect(await screen.findByText(/helper restarted/)).toBeInTheDocument();
	expect(screen.getByText(/→/)).toBeInTheDocument();
});

it('Load more follows next', async () => {
	stub({ '': { items: [ev(2)], next: 'c1' }, c1: { items: [ev(1)], next: '' } });
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Load more' }));
	expect(await screen.findByText('host1')).toBeInTheDocument();
	expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
});

it('Apply sends the type, ip and mac filters', async () => {
	stub({});
	render(Page);
	await vi.waitFor(() => expect(urls).toHaveLength(1));
	await fireEvent.click(screen.getByLabelText('decline'));
	await fireEvent.input(screen.getByLabelText('IP'), { target: { value: '10.0.0.7' } });
	await fireEvent.input(screen.getByLabelText('MAC'), { target: { value: 'aa:bb' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	await vi.waitFor(() => expect(urls).toHaveLength(2));
	expect(urls[1].searchParams.getAll('type')).toEqual(['decline']);
	expect(urls[1].searchParams.get('ip')).toBe('10.0.0.7');
	expect(urls[1].searchParams.get('mac')).toBe('aa:bb');
	expect(urls[1].searchParams.get('limit')).toBe('100');
});

it('shows an error', async () => {
	stub({ '': { items: [ev(2)], next: 'boom' } });
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Load more' }));
	expect(await screen.findByText(/Bad things/)).toBeInTheDocument();
});

it('the gap notice has a Reload button that reads the list again', async () => {
	stub({ '': { items: [ev(1)], next: '' } });
	render(Page);
	await screen.findByText('host1');
	const { gapNotice } = await import('../../../lib/stores/events');
	gapNotice.set(true);
	expect(await screen.findByText('Some events may be missing from this list after the connection dropped — reload')).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Reload' }));
	await vi.waitFor(() => expect(urls).toHaveLength(2));
});

it('Reload of the gap notice reads the applied filter, not what is typed', async () => {
	stub({ '': { items: [ev(1)], next: '' } });
	render(Page);
	await screen.findByText('host1');
	const { gapNotice } = await import('../../../lib/stores/events');
	await fireEvent.input(screen.getByLabelText('IP'), { target: { value: '10.0.0.7' } });
	gapNotice.set(true);
	await fireEvent.click(await screen.findByRole('button', { name: 'Reload' }));
	await vi.waitFor(() => expect(urls).toHaveLength(2));
	expect(urls[1].searchParams.has('ip')).toBe(false);
});

it('offers the stream-hung type and shows the line of such a row', async () => {
	const line = 'the dhcpd log stream had stopped delivering; last delivery unknown; reopened';
	stub({ '': { items: [ev(1, { type: 'stream-hung', ip: '', mac: '', name: '', line })], next: '' } });
	render(Page);
	expect(await screen.findByText(line)).toBeInTheDocument();
	expect(screen.getByLabelText('stream-hung')).toBeInTheDocument();
});
