import { render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310';
const PL = 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8311';
const st = vi.hoisted(() => ({ page: { params: {} as Record<string, string>, url: new URL('http://x/') } }));
vi.mock('$app/state', () => st);
import Page from './+page.svelte';

const pool = {
	id: PL,
	key: '192.168.35.10-192.168.35.20',
	subnet: SN,
	subnet_label: '10.5.0.0_24',
	ranges: [{ low: '192.168.35.10', high: '192.168.35.20' }],
	permits: [],
	failover_peer: '',
	options: [{ name: 'routers', op: 'option', value: '10.5.0.1' }],
	statements: [],
	comments: [],
	parent: SN,
	other: []
};
beforeEach(() => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = decodeURIComponent(new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (path === '/v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (path === `/v1/pools/${PL}`) return Response.json(pool);
		if (path === '/v1/classes') return Response.json({ classes: [] });
		if (path === '/v1/failover-peers') return Response.json({ failover_peers: [] });
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	st.page.params = { id: PL, tab };
	st.page.url = new URL(`http://x/network/pools/${PL}/${tab}`);
};

it('tab=options shows the options editor', async () => {
	at('options');
	render(Page);
	expect(await screen.findByRole('button', { name: 'Edit routers' })).toBeVisible();
});

it('tab=general links to the subnet and shows Other', async () => {
	at('general');
	render(Page);
	const link = await screen.findByRole('link', { name: '10.5.0.0_24' });
	expect(link).toHaveAttribute('href', `/network/subnets/${SN}/general`);
	expect(screen.getByText('Not edited by Mooring')).toBeInTheDocument();
});

it('the tab links point at the tabbed routes', async () => {
	at('general');
	render(Page);
	const nav = await screen.findByRole('navigation', { name: 'Sections' });
	await screen.findByRole('link', { name: '10.5.0.0_24' });
	for (const t of ['general', 'options', 'statements', 'blocks', 'history']) expect(nav.querySelector(`a[href="/network/pools/${PL}/${t}"]`)).not.toBeNull();
});
