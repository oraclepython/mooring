import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
import RestartDhcpd from './RestartDhcpd.svelte';

afterEach(() => vi.unstubAllGlobals());

const CONFIRM = 'Restart isc-dhcpd on ns10? DHCP stops for a few seconds and dhcpd loads dhcpd.conf as it is now.';

function stub(answer: () => Response | Promise<Response>) {
	const posts: { method: string; path: string; ifMatch: string | null; body: string }[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		posts.push({ method: req.method, path: new URL(req.url, 'http://x').pathname, ifMatch: req.headers.get('If-Match'), body: await req.text() });
		return answer();
	});
	return posts;
}
const open = async () => {
	await fireEvent.click(screen.getByRole('button', { name: 'Restart dhcpd' }));
};

it('the button opens the confirm; Cancel posts nothing', async () => {
	const posts = stub(() => Response.json({}));
	render(RestartDhcpd);
	await open();
	expect(screen.getByText(CONFIRM)).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
	expect(screen.queryByText(CONFIRM)).toBeNull();
	expect(posts).toHaveLength(0);
});

it('confirm posts /v1/dhcpd/restart with no body and no If-Match; 200 shows the loaded line', async () => {
	const posts = stub(() => Response.json({ result: 'loaded', restarted_at: '2026-12-10T10:00:00Z' }));
	render(RestartDhcpd);
	await open();
	await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
	expect(await screen.findByText('dhcpd restarted and loaded the config.')).toBeInTheDocument();
	expect(posts).toEqual([{ method: 'POST', path: '/v1/dhcpd/restart', ifMatch: null, body: '' }]);
	expect(screen.queryByText(CONFIRM)).toBeNull();
});

it('502 dhcpd_not_ready shows the sentence, the restart time and the problems', async () => {
	stub(() =>
		Response.json(
			{ title: 'dhcpd did not become ready', code: 'dhcpd_not_ready', result: 'not_ready', restarted_at: '2026-12-10T10:00:00Z', problems: ['line 3: bad option', 'line 9: <masked>'] },
			{ status: 502 }
		)
	);
	render(RestartDhcpd);
	await open();
	await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
	expect(await screen.findByText('dhcpd did not come back:')).toBeInTheDocument();
	expect(screen.getByText('line 3: bad option')).toBeInTheDocument();
	expect(screen.getByText('line 9: <masked>')).toBeInTheDocument();
	expect(screen.getByText(new RegExp(new Date('2026-12-10T10:00:00Z').toLocaleString()))).toBeInTheDocument();
});

it('502 dhcpd_restart_failed shows an error, not the "did not come back" list', async () => {
	stub(() => Response.json({ title: 'The restart failed', code: 'dhcpd_restart_failed' }, { status: 502 }));
	render(RestartDhcpd);
	await open();
	await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
	expect(await screen.findByText('The restart failed')).toBeInTheDocument();
	expect(screen.queryByText('dhcpd did not come back:')).toBeNull();
});

it.each([
	[409, 'A deployment is running'],
	[503, 'The helper is unavailable'],
	[504, 'The helper did not answer']
])('%i shows the problem title through the problem display', async (status, title) => {
	stub(() => Response.json({ title }, { status }));
	render(RestartDhcpd);
	await open();
	await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
	expect(await screen.findByText(title)).toBeInTheDocument();
	expect(screen.getByRole('alert')).toBeInTheDocument();
});

it('the button is disabled while the request runs', async () => {
	let release!: (r: Response) => void;
	stub(() => new Promise<Response>((r) => (release = r)));
	render(RestartDhcpd);
	await open();
	await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Restart dhcpd' })).toBeDisabled());
	release(Response.json({ result: 'loaded', restarted_at: '2026-12-10T10:00:00Z' }));
	await screen.findByText('dhcpd restarted and loaded the config.');
	expect(screen.getByRole('button', { name: 'Restart dhcpd' })).toBeEnabled();
});
