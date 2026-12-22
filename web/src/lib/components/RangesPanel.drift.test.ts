import { render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
import RangesPanel from './RangesPanel.svelte';
import { connectDrift } from '../stores/drift';

// the real drift store: a drift event of the stream makes the panel read its pools again (B-148)
class FakeES {
	static made: FakeES[] = [];
	onopen: (() => void) | null = null;
	onerror: (() => void) | null = null;
	readyState = 1;
	listeners: Record<string, ((e: { data: string }) => void)[]> = {};
	constructor(public url: string) {
		FakeES.made.push(this);
	}
	addEventListener(n: string, f: (e: { data: string }) => void) {
		(this.listeners[n] ??= []).push(f);
	}
	close() {}
	fire(n: string, data: unknown) {
		for (const f of this.listeners[n] ?? []) f({ data: JSON.stringify(data) });
	}
}
const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310';
let poolGets = 0;
afterEach(() => vi.unstubAllGlobals());

it('a drift event of the stream reads the pools again', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const key = `${req.method} ${decodeURIComponent(u.pathname)}`;
		if (key === 'GET /v1/profile') return new Response(null, { status: 404 });
		if (key === 'GET /v1/pools') {
			poolGets++;
			return Response.json({ pools: [{ id: 'pool=1', key: 'p', ranges: [{ low: '192.168.40.151', high: '192.168.40.200' }] }] });
		}
		if (key === 'GET /v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		return Response.json({});
	});
	render(RangesPanel, { subnetId: SN, network: '192.168.40.0/24' });
	await waitFor(() => expect(screen.getByLabelText('Pool p · range #0 low')).toBeInTheDocument());
	expect(poolGets).toBe(1);
	const close = connectDrift((u) => new FakeES(u) as unknown as EventSource);
	FakeES.made[0].fire('drift', { id: 'b', kind: 'clear', detected_at: 'x' });
	await waitFor(() => expect(poolGets).toBe(2));
	close();
});
