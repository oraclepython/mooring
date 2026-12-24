import { fmtTime } from '../time';
import { get } from 'svelte/store';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, expect, it, vi } from 'vitest';
import RestartDhcpd from './RestartDhcpd.svelte';
import RestartResult from './RestartResult.svelte';
import { lastRestart } from '../stores/drift';
import { onDeployResult, onDeployStep, operation } from '../stores/operations';

const mount = () => {
	render(RestartResult);
	render(RestartDhcpd);
};

afterEach(() => {
	vi.unstubAllGlobals();
	lastRestart.set(null);
});

const CONFIRM = 'Restart isc-dhcpd on ns10? DHCP stops for a few seconds and dhcpd loads dhcpd.conf as it is now.';

function stub(answer: () => Response | Promise<Response>) {
	const posts: { method: string; path: string; ifMatch: string | null; body: string }[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		if (req.method === 'POST') posts.push({ method: req.method, path: new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname, ifMatch: req.headers.get('If-Match'), body: await req.text() });
		return req.method === 'POST' ? answer() : Response.json({});
	});
	return posts;
}
const open = async () => {
	await fireEvent.click(screen.getByRole('button', { name: 'Restart dhcpd' }));
};

it('the button opens the confirm; Cancel posts nothing', async () => {
	const posts = stub(() => Response.json({}));
	mount();
	await open();
	expect(screen.getByText(CONFIRM)).toBeInTheDocument();
	await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
	expect(screen.queryByText(CONFIRM)).toBeNull();
	expect(posts).toHaveLength(0);
});

it('confirm posts /v1/dhcpd/restart with no body and no If-Match; 200 shows the loaded line', async () => {
	const posts = stub(() => Response.json({ result: 'loaded', restarted_at: '2026-12-10T10:00:00Z' }));
	mount();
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
	mount();
	await open();
	await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
	expect(await screen.findByText('dhcpd did not come back:')).toBeInTheDocument();
	expect(screen.getByText('line 3: bad option')).toBeInTheDocument();
	expect(screen.getByText('line 9: <masked>')).toBeInTheDocument();
	expect(screen.getByText(new RegExp(fmtTime('2026-12-10T10:00:00Z')))).toBeInTheDocument();
});

it('502 dhcpd_restart_failed shows an error, not the "did not come back" list', async () => {
	stub(() => Response.json({ title: 'The restart failed', code: 'dhcpd_restart_failed' }, { status: 502 }));
	mount();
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
	mount();
	await open();
	await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
	expect(await screen.findByText(title)).toBeInTheDocument();
	expect(screen.getByRole('alert')).toBeInTheDocument();
});

it('the button is disabled while the request runs', async () => {
	let release!: (r: Response) => void;
	stub(() => new Promise<Response>((r) => (release = r)));
	mount();
	await open();
	await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Restart dhcpd' })).toBeDisabled());
	release(Response.json({ result: 'loaded', restarted_at: '2026-12-10T10:00:00Z' }));
	await screen.findByText('dhcpd restarted and loaded the config.');
	expect(screen.getByRole('button', { name: 'Restart dhcpd' })).toBeEnabled();
});

it('a double click on Restart posts once', async () => {
	let release!: (r: Response) => void;
	const posts = stub(() => new Promise<Response>((r) => (release = r)));
	render(RestartDhcpd);
	await open();
	const b = screen.getByRole('button', { name: 'Restart' });
	await fireEvent.click(b);
	await fireEvent.click(b);
	release(Response.json({ result: 'loaded', restarted_at: 'x' }));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Restart dhcpd' })).toBeEnabled());
	expect(posts).toHaveLength(1);
});

it('a restart refreshes the drift store: GET /v1/drift after the POST', async () => {
	const paths: string[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		paths.push(req.method + ' ' + new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname);
		if (req.method === 'GET') return Response.json({ dhcpd: { state: 'loaded', started_at: '', file_changed_at: '', loaded_at: '', gate: { open: true, reason: '', since: '' } } });
		return Response.json({ result: 'loaded', restarted_at: 'x' });
	});
	render(RestartDhcpd);
	await open();
	await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
	await waitFor(() => expect(paths).toContain('GET /v1/drift'));
	expect(paths.indexOf('GET /v1/drift')).toBeGreaterThan(paths.indexOf('POST /v1/dhcpd/restart'));
});

it('Dismiss clears the result', async () => {
	stub(() => Response.json({ result: 'loaded', restarted_at: 'x' }));
	mount();
	await open();
	await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
	await screen.findByText('dhcpd restarted and loaded the config.');
	await fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
	expect(screen.queryByText('dhcpd restarted and loaded the config.')).toBeNull();
});

it('202 shows the steps inline; a 200 result becomes the loaded line', async () => {
	operation.set(null);
	const posts: (string | null)[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		if (req.method === 'POST') {
			posts.push(req.headers.get('Prefer'));
			return Response.json({ id: 'r1', kind: 'restart', status: 'running', started: 'x' }, { status: 202 });
		}
		return Response.json({});
	});
	mount();
	await open();
	await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Restart dhcpd' })).toBeDisabled());
	expect(posts).toEqual(['respond-async']);
	onDeployStep({ id: 'r1', kind: 'restart', step: 'wait-ready', state: 'start', at: '2026-12-10T10:00:00Z' });
	expect(await screen.findByText('wait-ready')).toBeInTheDocument();
	onDeployResult({ id: 'r1', kind: 'restart', status: 'loaded', http_status: 200, body: { result: 'loaded', restarted_at: 'x' } });
	expect(await screen.findByText('dhcpd restarted and loaded the config.')).toBeInTheDocument();
	await waitFor(() => expect(screen.getByRole('button', { name: 'Restart dhcpd' })).toBeEnabled());
});

it('202 then a 502 not_ready result shows the problems', async () => {
	operation.set(null);
	vi.stubGlobal('fetch', async (req: Request) =>
		req.method === 'POST' ? Response.json({ id: 'r2', kind: 'restart', status: 'running', started: 'x' }, { status: 202 }) : Response.json({})
	);
	mount();
	await open();
	await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
	await waitFor(() => expect(get(operation)?.id).toBe('r2'));
	onDeployResult({ id: 'r2', kind: 'restart', status: 'not_ready', http_status: 502, body: { result: 'not_ready', restarted_at: '2026-12-10T10:00:00Z', problems: ['line 3: bad option'] } });
	expect(await screen.findByText('dhcpd did not come back:')).toBeInTheDocument();
	expect(screen.getByText('line 3: bad option')).toBeInTheDocument();
});

it('steps show from the 202 until the result; not_ready does not wait for a first DHCPACK', async () => {
	operation.set(null);
	vi.stubGlobal('fetch', async (req: Request) =>
		req.method === 'POST' ? Response.json({ id: 'r3', kind: 'restart', status: 'running', started: 'x' }, { status: 202 }) : Response.json({})
	);
	mount();
	await open();
	await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
	await waitFor(() => expect(get(operation)?.id).toBe('r3'));
	onDeployStep({ id: 'r3', kind: 'restart', step: 'restart', state: 'ok', at: '2026-12-10T10:00:00Z' });
	expect(await screen.findByText('restart')).toBeInTheDocument();
	onDeployResult({ id: 'r3', kind: 'restart', status: 'not_ready', http_status: 502, body: { result: 'not_ready', problems: [] } });
	await screen.findByText('dhcpd did not come back:');
	expect(screen.queryByText('waiting for the first DHCPACK')).toBeNull();
	expect(screen.queryByText('restart')).toBeNull();
});
