import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../../lib/testing-page.svelte'));
import { page as st } from '../../../../lib/testing-page.svelte';
import Page from './+page.svelte';

const global = { options: [{ name: 'routers', op: 'option', value: '1' }], statements: [{ keyword: 'ddns-updates', text: 'ddns-updates on;' }], other: [{ kind: 'include', text: 'include "x";' }] };
beforeEach(() => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const path = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname;
		if (path === '/v1/global') return Response.json(global, { headers: { ETag: '"g1"' } });
		if (req.method === 'PUT' && path === '/v1/global/options/routers') return Response.json({ ...global, warnings: [{ check: 'C9', subject: 'routers', message: 'careful' }], effects: [] }, { headers: { ETag: '"g2"' } });
		if (path === '/v1/global/blocks') return Response.json({ blocks: [] });
		return new Response(null, { status: 500 });
	});
});
afterEach(() => vi.unstubAllGlobals());
const at = (tab: string) => {
	st.params = { tab };
	st.url = new URL(`http://x/config/global/${tab}`);
};

it('tab=statements shows the statements editor', async () => {
	at('statements');
	render(Page);
	expect(await screen.findByRole('button', { name: '+ statement' })).toBeVisible();
	expect(screen.queryByRole('button', { name: 'Edit routers' })).toBeNull();
});

it('tab=options shows the options editor', async () => {
	at('options');
	render(Page);
	expect(await screen.findByRole('button', { name: 'Edit routers' })).toBeVisible();
});

it('tab=other shows what Mooring does not edit', async () => {
	at('other');
	render(Page);
	expect(await screen.findByText('include "x";')).toBeVisible();
});

it('the tab links point at the tabbed routes', async () => {
	at('options');
	render(Page);
	const nav = await screen.findByRole('navigation', { name: 'Sections' });
	for (const t of ['options', 'statements', 'blocks', 'other']) expect(nav.querySelector(`a[href="/config/global/${t}"]`)).not.toBeNull();
});

it('a warning of an option write shows on Options only and is gone after a look at Statements', async () => {
	at('options');
	render(Page);
	await fireEvent.click(await screen.findByRole('button', { name: 'Edit routers' }));
	await fireEvent.click(screen.getByRole('button', { name: 'Apply to draft' }));
	expect(await screen.findByText(/careful/)).toBeVisible();
	at('statements');
	await screen.findByRole('button', { name: '+ statement' });
	expect(screen.queryByText(/careful/)).toBeNull();
	at('options');
	await screen.findByRole('button', { name: 'Edit routers' });
	expect(screen.queryByText(/careful/)).toBeNull();
});
