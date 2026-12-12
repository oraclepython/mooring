import { fireEvent, render, screen } from '@testing-library/svelte';
import { expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import LoginOverlay from './LoginOverlay.svelte';
import { api } from '../api/client';
import { installAuthGuard } from '../stores/session';

it('a 401 shows the overlay; after login the page keeps its typed text', async () => {
	let draftStatus = 401;
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/session') return new Response(null, { status: 204 });
		if (u.pathname === '/v1/draft')
			return draftStatus === 401
				? new Response(null, { status: 401 })
				: Response.json({ changes: [], warnings: [] });
		return new Response(null, { status: 500 });
	});
	installAuthGuard();
	const page = document.createElement('input');
	page.setAttribute('aria-label', 'page field');
	document.body.append(page);
	render(LoginOverlay);
	await fireEvent.input(page, { target: { value: 'half-typed' } });
	expect(screen.queryByRole('dialog')).toBeNull();

	await api.GET('/v1/draft');
	expect(await screen.findByRole('dialog')).toBeInTheDocument();

	draftStatus = 200;
	await fireEvent.input(screen.getByLabelText('API token'), { target: { value: 'tok' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Log in' }));
	await vi.waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
	expect(page.value).toBe('half-typed');
});
