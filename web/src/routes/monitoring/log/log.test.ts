import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
import { connectDrift } from '../../../lib/stores/drift';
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
afterEach(() => {
	close();
	vi.unstubAllGlobals();
});
const line = (seq: number) => ({ seq, time: '2026-12-10T10:00:00Z', line: `DHCPACK ${seq}` });
function setup(answer?: () => Response) {
	const es = new FakeES();
	close = connectDrift(() => es as unknown as EventSource);
	const urls: string[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		urls.push(u.pathname + u.search);
		if (u.pathname === '/v1/log') {
			if (answer) return answer();
			return u.searchParams.get('before')
				? Response.json({ lines: [line(1)], page: { total: 3, limit: 2 } })
				: Response.json({ lines: [line(3), line(2)], page: { total: 3, limit: 2, next: 2 } });
		}
		return Response.json({});
	});
	return { es, urls };
}

it('renders lines, prepends a live line, pause holds it, resume shows it', async () => {
	const { es } = setup();
	render(Page);
	expect(await screen.findByText('DHCPACK 3')).toBeInTheDocument();
	es.fire('log-line', line(4));
	expect(await screen.findByText('DHCPACK 4')).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
	es.fire('log-line', line(5));
	expect(await screen.findByText('paused, 1 new lines')).toBeInTheDocument();
	expect(screen.queryByText('DHCPACK 5')).toBeNull();
	await fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
	expect(await screen.findByText('DHCPACK 5')).toBeInTheDocument();
});

it('Older follows the cursor, Newest returns', async () => {
	const { urls } = setup();
	render(Page);
	await screen.findByText('DHCPACK 3');
	await fireEvent.click(screen.getByRole('button', { name: 'Older' }));
	expect(await screen.findByText('DHCPACK 1')).toBeInTheDocument();
	expect(urls.some((u) => u.includes('before=2'))).toBe(true);
	await fireEvent.click(screen.getByRole('button', { name: 'Newest' }));
	await waitFor(() => expect(screen.getByText('DHCPACK 3')).toBeInTheDocument());
});

it('a 503 helper_unavailable shows the problem', async () => {
	setup(() => Response.json({ status: 503, title: 'The helper is unavailable', code: 'helper_unavailable' }, { status: 503, headers: { 'Content-Type': 'application/problem+json' } }));
	render(Page);
	expect(await screen.findByText('The helper is unavailable')).toBeInTheDocument();
});
