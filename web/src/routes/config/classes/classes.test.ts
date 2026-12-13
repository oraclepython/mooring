import { render, screen } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import Classes from './+page.svelte';

const A = 'class=01a2421f-1f6d-7173-ac8f-e711a9bf8330';
const B = 'class=01a2421f-1f6d-7173-ac8f-e711a9bf8331';
afterEach(() => vi.unstubAllGlobals());

it('lists classes with keyword and subclass count, rows linking by id', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const p = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname;
		if (p === '/v1/classes')
			return Response.json({ classes: [{ id: A, name: 'phones', keyword: 'vendor-class', subclasses: [{ id: 'subclass=01a2421f-1f6d-7173-ac8f-e711a9bf8350', data: '"x"' }, { id: 'subclass=01a2421f-1f6d-7173-ac8f-e711a9bf8351', data: '"y"' }, { id: 'subclass=01a2421f-1f6d-7173-ac8f-e711a9bf8352', data: '"z"' }] }, { id: B, name: 'plain', keyword: 'class', subclasses: [] }], page: { total: 2, offset: 0, limit: 50 } });
		return new Response(null, { status: 500 });
	});
	render(Classes);
	expect(await screen.findByText('phones')).toBeVisible();
	expect(screen.getByText('vendor-class')).toBeVisible();
	expect(screen.getByText('3')).toBeVisible();
	expect(document.querySelector(`a[href="/config/classes/${A}/general"]`)).not.toBeNull();
	expect(screen.getByRole('link', { name: 'New class' })).toHaveAttribute('href', '/config/classes/new');
});
