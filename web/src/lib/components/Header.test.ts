import { fireEvent, render, screen } from '@testing-library/svelte';
import { beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
import { goto } from '$app/navigation';
import Header from './Header.svelte';
import { instance } from '../stores/instance';

beforeEach(() => {
	vi.stubGlobal('matchMedia', () => ({ matches: false }));
	instance.set(null);
});

it('shows the host name until the instance is known, then the FQDN with its source as title', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/instance') return Response.json({ label: 'ns10', fqdn: 'ns10.example.net', fqdn_source: 'ptr', address: '10.0.0.2' });
		return Response.json({ items: [], next: '', unread: 0 });
	});
	render(Header);
	expect(screen.getByText(location.hostname)).toBeInTheDocument();
	const el = await screen.findByText('ns10.example.net');
	expect(el).toHaveAttribute('title', 'PTR of 10.0.0.2');
});

it('a label source explains why', async () => {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/instance') return Response.json({ label: 'ns10', fqdn: 'ns10', fqdn_source: 'label', reason: 'no PTR record' });
		return Response.json({ items: [], next: '', unread: 0 });
	});
	render(Header);
	expect((await screen.findByText('ns10')).getAttribute('title')).toBe('label: no PTR record');
});

it('log out without an answer says so and stays on the page', async () => {
	let down = true;
	vi.mocked(goto).mockClear();
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname === '/v1/session' && req.method === 'DELETE') {
			if (down) throw new TypeError('Failed to fetch');
			return new Response(null, { status: 204 });
		}
		return Response.json({ items: [], next: '', unread: 0 });
	});
	render(Header);
	await fireEvent.click(screen.getByRole('button', { name: 'Log out' }));
	expect(await screen.findByRole('alert')).toHaveTextContent('Not logged out');
	expect(goto).not.toHaveBeenCalled();
	down = false;
	await fireEvent.click(screen.getByRole('button', { name: 'Log out' }));
	await vi.waitFor(() => expect(goto).toHaveBeenCalledWith('/login'));
});
