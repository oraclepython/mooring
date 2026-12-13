import { render, screen } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('../../../lib/testing-page.svelte'));
import Groups from './+page.svelte';

const A = 'group=01a2421f-1f6d-7173-ac8f-e711a9bf8330';
const B = 'group=01a2421f-1f6d-7173-ac8f-e711a9bf8331';
afterEach(() => vi.unstubAllGlobals());

it('lists groups with member counts, anonymous ones named, rows linking by id', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const p = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname;
		if (p === '/v1/groups') return Response.json({ groups: [{ id: A, name: 'kids', parent: 'global', members: [{ kind: 'host', id: 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8340', name: 'tv' }, { kind: 'group', id: B, name: '' }] }, { id: B, name: '', parent: A, members: [] }], page: { total: 2, offset: 0, limit: 50 } });
		return new Response(null, { status: 500 });
	});
	render(Groups);
	expect(await screen.findByText('kids')).toBeVisible();
	expect(screen.getByText('(anonymous)')).toBeVisible();
	expect(screen.getByText('2')).toBeVisible();
	expect(document.querySelector(`a[href="/config/groups/${A}/general"]`)).not.toBeNull();
	expect(screen.getByRole('link', { name: 'New group' })).toHaveAttribute('href', '/config/groups/new');
});
