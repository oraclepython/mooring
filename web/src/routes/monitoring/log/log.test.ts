import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { connectDrift } from '../../../lib/stores/drift';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import { goto } from '$app/navigation';
import { page as pg } from '../../../lib/testing-page.svelte';
import Page from './+page.svelte';

class FakeES {
	listeners: Record<string, ((e: { data: string }) => void)[]> = {};
	onopen: (() => void) | null = null;
	addEventListener(n: string, f: (e: { data: string }) => void) {
		(this.listeners[n] ??= []).push(f);
	}
	close() {}
	fire(n: string, data: unknown) {
		for (const f of this.listeners[n] ?? []) f({ data: JSON.stringify(data) });
	}
}
let close = () => {};
beforeEach(() => {
	pg.url = new URL('http://x/monitoring/log');
	vi.mocked(goto).mockReset();
	vi.mocked(goto).mockImplementation(async (to) => {
		pg.url = new URL(String(to), pg.url);
	});
});
afterEach(() => {
	close();
	vi.unstubAllGlobals();
});
const line = (seq: number) => ({ seq, time: '2026-12-10T10:00:00Z', line: `DHCPACK ${seq}` });
let all: ReturnType<typeof line>[] = [];
function setup(seqs: number[] = [3, 2, 1], answer?: () => Response) {
	all = seqs.map(line);
	const es = new FakeES();
	close = connectDrift(() => es as unknown as EventSource);
	const urls: URL[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname !== '/v1/log') return Response.json({});
		urls.push(u);
		if (answer) return answer();
		const offset = Number(u.searchParams.get('offset') ?? 0);
		const limit = Number(u.searchParams.get('limit'));
		return Response.json({ lines: all.slice(offset, offset + limit), page: { total: all.length, limit } });
	});
	return { es, urls };
}
const shown = () => [...document.querySelectorAll('tbody tr td.mono')].map((e) => Number(e.textContent!.split(' ')[1]));

it('page 1 takes a live line at the top and keeps the page size', async () => {
	pg.url = new URL('http://x/monitoring/log?limit=2');
	const { es } = setup();
	render(Page);
	await waitFor(() => expect(shown()).toEqual([3, 2]));
	es.fire('log-line', line(4));
	await waitFor(() => expect(shown()).toEqual([4, 3]));
	expect(screen.getByText('1–2 of 4')).toBeInTheDocument();
	expect(screen.queryByRole('button', { name: 'Older' })).toBeNull();
});

it('pause holds the lines, resume puts them in', async () => {
	const { es } = setup();
	render(Page);
	await screen.findByText('DHCPACK 3');
	await fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
	es.fire('log-line', line(5));
	expect(await screen.findByText('paused, 1 new lines')).toBeInTheDocument();
	expect(shown()).toEqual([3, 2, 1]);
	await fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
	await waitFor(() => expect(shown()).toEqual([5, 3, 2, 1]));
});

it('a reopened stream reads page 1 again', async () => {
	const { es, urls } = setup();
	render(Page);
	await screen.findByText('DHCPACK 3');
	all = [line(4), ...all];
	es.onopen!();
	await waitFor(() => expect(shown()).toEqual([4, 3, 2, 1]));
	expect(urls.length).toBeGreaterThan(1);
});

it('while paused a reopened stream adds no rows; resume reads page 1 again', async () => {
	const { es } = setup();
	render(Page);
	await screen.findByText('DHCPACK 3');
	await fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
	all = [line(4), ...all];
	es.onopen!();
	await new Promise((r) => setTimeout(r, 20));
	expect(shown()).toEqual([3, 2, 1]);
	await fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
	await waitFor(() => expect(shown()).toEqual([4, 3, 2, 1]));
});

it('a later page has no Pause, stands still and says "1 new"', async () => {
	pg.url = new URL('http://x/monitoring/log?offset=2&limit=2');
	const { es, urls } = setup();
	render(Page);
	await waitFor(() => expect(shown()).toEqual([1]));
	expect(urls[0].searchParams.get('offset')).toBe('2');
	expect(screen.queryByRole('button', { name: 'Pause' })).toBeNull();
	es.fire('log-line', line(4));
	expect(await screen.findByText('1 new')).toBeInTheDocument();
	expect(shown()).toEqual([1]);
	await fireEvent.click(screen.getByRole('button', { name: 'Go to the newest' }));
	expect(pg.url.search).toBe('?limit=2');
});

it('on a later page a reopened stream counts the missed lines once', async () => {
	pg.url = new URL('http://x/monitoring/log?offset=2&limit=2');
	const { es, urls } = setup();
	es.onopen!(); // the store learns where the log stands
	await new Promise((r) => setTimeout(r, 20));
	render(Page);
	await waitFor(() => expect(shown()).toEqual([1]));
	all = [8, 7, 6, 5, 4, 3, 2, 1].map(line);
	es.onopen!();
	expect(await screen.findByText('5 new')).toBeInTheDocument();
	await new Promise((r) => setTimeout(r, 20));
	expect(screen.getByText('5 new')).toBeInTheDocument();
	expect(urls.filter((u) => u.searchParams.get('limit') === '1')).toEqual([]);
});

it('leaving page 1 ends the pause', async () => {
	pg.url = new URL('http://x/monitoring/log?limit=2');
	setup();
	render(Page);
	await screen.findByText('DHCPACK 3');
	await fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
	await waitFor(() => expect(shown()).toEqual([1]));
	await fireEvent.click(screen.getByRole('button', { name: 'Prev' }));
	expect(await screen.findByRole('button', { name: 'Pause' })).toBeInTheDocument();
});

it('a 503 helper_unavailable shows the problem', async () => {
	setup([], () => Response.json({ status: 503, title: 'The helper is unavailable', code: 'helper_unavailable' }, { status: 503, headers: { 'Content-Type': 'application/problem+json' } }));
	render(Page);
	expect(await screen.findByText('The helper is unavailable')).toBeInTheDocument();
});
