import { render, screen } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
import { tick } from 'svelte';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../testing-page.svelte'));
import { page as pg } from '../testing-page.svelte';
import SubnetPools from './SubnetPools.svelte';

afterEach(() => vi.unstubAllGlobals());
const S = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310';
const body = (key: string) => Response.json({ pools: [{ id: 'pool=1', key, failover_peer_name: '' }], page: { total: 60, offset: 0, limit: 25 } });

it('a slow pools page 1 does not replace page 2', async () => {
	let release: (r: Response) => void = () => {};
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.searchParams.get('offset') === '25') return body('page-two');
		return new Promise<Response>((res) => (release = res));
	});
	pg.url = new URL('http://x/network/subnets/s/pools');
	render(SubnetPools, { subnetId: S });
	await tick();
	pg.url = new URL('http://x/network/subnets/s/pools?offset=25');
	expect(await screen.findByText('page-two')).toBeVisible();
	release(body('page-one'));
	await new Promise((r) => setTimeout(r, 20));
	expect(screen.queryByText('page-one')).toBeNull();
	expect(screen.getByText('page-two')).toBeVisible();
});

it('a failed pools read says so', async () => {
	vi.stubGlobal('fetch', async () => {
		throw new TypeError('down');
	});
	pg.url = new URL('http://x/network/subnets/s/pools');
	render(SubnetPools, { subnetId: S });
	expect(await screen.findByText(/No answer from the API/)).toBeVisible();
	expect(screen.getByText('Could not be read.')).toBeVisible();
	expect(screen.queryByText('No pools in this subnet.')).toBeNull();
});
