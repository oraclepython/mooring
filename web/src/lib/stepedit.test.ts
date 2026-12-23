import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
const goto = vi.fn();
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
const st = vi.hoisted(() => ({ page: { params: {} as Record<string, string>, url: new URL('http://x/') } }));
vi.mock('$app/state', () => st);
import ResNew from '../routes/network/reservations/new/+page.svelte';
import ResEntity from '../routes/network/reservations/[id]/[tab]/+page.svelte';
import PoolNew from '../routes/network/pools/new/+page.svelte';
import SubnetEntity from '../routes/network/subnets/[id]/[tab]/+page.svelte';
import Global from '../routes/config/global/[tab]/+page.svelte';
import { batch, clear, queue } from './stores/batch';
import { canonicalForm, entityStep, finishStep, rowOf, rowStep, type StepState } from './stepedit';
import { forSending } from './stores/secrets';

const NAS = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8295';
const NEW = 'host=01a2421f-1f6d-7173-ac8f-e711a9bf8297';
const SN = 'subnet=01a2421f-1f6d-7173-ac8f-e711a9bf8310';
const PL = 'pool=01a2421f-1f6d-7173-ac8f-e711a9bf8311';
const nas = {
	id: NAS,
	name: 'nas-01',
	mac: 'aa:bb:cc:00:00:01',
	hardware: { type: 'ethernet', address: 'aa:bb:cc:00:00:01' },
	fixed_addresses: ['192.0.2.21'],
	options: [],
	statements: [],
	parent: 'global',
	other: []
};
function mock(answers: Record<string, () => Response> = {}) {
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		const key = `${req.method} ${decodeURIComponent(u.pathname)}`;
		if (answers[key]) return answers[key]();
		if (key === 'GET /v1/draft') return Response.json({}, { headers: { ETag: '"d1"' } });
		if (key === 'POST /v1/draft/batch/check') return Response.json({ step: (await req.json()).step, warnings: [] });
		return new Response(null, { status: 500 });
	});
}
const at = (path: string, params: Record<string, string> = {}) => {
	st.page.url = new URL(`http://x${path}`);
	st.page.params = params;
};
const other = { method: 'POST', path: '/v1/keys', body: { name: 'k' }, form: '/keys/new' } as const;
beforeEach(() => {
	clear();
	goto.mockReset();
});
afterEach(() => vi.unstubAllGlobals());

it('reservation create step: Update step replaces it in place, form unchanged, back to /batch', async () => {
	mock();
	queue({ ...other });
	queue({ method: 'POST', path: '/v1/reservations', body: { name: 'cam-1', mac: 'aa:bb:cc:00:00:09', client_id: '"old"', id: NEW }, form: '/network/reservations/new' });
	queue({ ...other });
	at('/network/reservations/new?step=1');
	render(ResNew);
	expect(screen.getByText('Editing batch step 2')).toBeInTheDocument();
	expect(screen.getByLabelText('Name')).toHaveValue('cam-1');
	expect(screen.getByLabelText('MAC address')).toHaveValue('aa:bb:cc:00:00:09');
	expect(screen.getByLabelText('Client ID')).toHaveValue('"old"');
	expect(screen.queryByRole('button', { name: 'Add to batch' })).not.toBeInTheDocument();
	expect(screen.queryByRole('button', { name: 'Create in draft' })).not.toBeInTheDocument();
	await fireEvent.input(screen.getByLabelText('Client ID'), { target: { value: '"new"' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Update step' }));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Update step' })).not.toBeDisabled());
	const q = get(batch);
	expect(q).toHaveLength(3);
	expect(q[1]).toEqual({ method: 'POST', path: '/v1/reservations', body: { name: 'cam-1', mac: 'aa:bb:cc:00:00:09', client_id: '"new"', id: NEW }, form: '/network/reservations/new' });
	expect(goto).toHaveBeenCalledWith('/operations/batch');
});

it('Cancel leaves the queue unchanged and returns to /batch', async () => {
	mock();
	const op = { method: 'POST', path: '/v1/reservations', body: { name: 'cam-1' }, form: '/network/reservations/new' } as const;
	queue({ ...op });
	at('/network/reservations/new?step=0');
	render(ResNew);
	await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'changed' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
	expect(get(batch)).toEqual([op]);
	expect(goto).toHaveBeenCalledWith('/operations/batch');
});

it('a mismatched or invalid step shows the note and the normal form', async () => {
	mock();
	queue({ ...other });
	for (const q of ['?step=0', '?step=7', '?step=x']) {
		at(`/network/reservations/new${q}`);
		const { unmount } = render(ResNew);
		expect(screen.getByText('That batch step no longer matches this page')).toBeInTheDocument();
		expect(screen.getByRole('button', { name: 'Create in draft' })).toBeInTheDocument();
		expect(screen.queryByText(/Editing batch step/)).not.toBeInTheDocument();
		unmount();
	}
});

it('reservation PATCH step on an existing host: loaded values with the queued change on top; Update sends the diff', async () => {
	mock({ [`GET /v1/reservations/${NAS}`]: () => Response.json(nas, { headers: { ETag: '"d1"' } }) });
	queue({ method: 'PATCH', path: `/v1/reservations/${NAS}`, body: { fixed_addresses: ['192.0.2.99'] }, form: `/network/reservations/${NAS}/general` });
	at(`/network/reservations/${NAS}/general?step=0`, { id: NAS, tab: 'general' });
	render(ResEntity);
	expect(await screen.findByLabelText('Fixed addresses')).toHaveValue('192.0.2.99');
	expect(screen.getByLabelText('MAC address')).toHaveValue('aa:bb:cc:00:00:01');
	expect(screen.queryByRole('button', { name: 'Delete…' })).not.toBeInTheDocument();
	await fireEvent.input(screen.getByLabelText('Fixed addresses'), { target: { value: '192.0.2.77' } });
	await fireEvent.input(screen.getByLabelText('Client ID'), { target: { value: '"c"' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Update step' }));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Update step' })).not.toBeDisabled());
	expect(get(batch)).toEqual([{ method: 'PATCH', path: `/v1/reservations/${NAS}`, body: { fixed_addresses: ['192.0.2.77'], client_id: '"c"' }, form: `/network/reservations/${NAS}/general` }]);
	expect(goto).toHaveBeenCalledWith('/operations/batch');
});

it('reservation PATCH step whose GET is 404: filled from the queued body, name from the queued create', async () => {
	mock({ [`GET /v1/reservations/${NEW}`]: () => Response.json({ title: 'not found', status: 404 }, { status: 404, headers: { 'Content-Type': 'application/problem+json' } }) });
	queue({ method: 'POST', path: '/v1/reservations', body: { name: 'new-host', id: NEW }, form: '/network/reservations/new' });
	queue({ method: 'PATCH', path: `/v1/reservations/${NEW}`, body: { fixed_addresses: ['192.0.2.5'] }, form: `/network/reservations/${NEW}/general` });
	at(`/network/reservations/${NEW}/general?step=1`, { id: NEW, tab: 'general' });
	render(ResEntity);
	expect(await screen.findByLabelText('Fixed addresses')).toHaveValue('192.0.2.5');
	expect(screen.getByLabelText('Name')).toHaveValue('new-host');
	await fireEvent.input(screen.getByLabelText('Fixed addresses'), { target: { value: '192.0.2.6' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Update step' }));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Update step' })).not.toBeDisabled());
	expect(get(batch)[1]).toEqual({ method: 'PATCH', path: `/v1/reservations/${NEW}`, body: { name: 'new-host', fixed_addresses: ['192.0.2.6'] }, form: `/network/reservations/${NEW}/general` });
});

it('subnet pool create step', async () => {
	mock();
	const form = `/network/pools/new?subnet=${SN}`;
	queue({ method: 'POST', path: '/v1/pools', body: { id: PL, subnet: SN, ranges: [{ low: '10.5.0.10', high: '10.5.0.20' }], permits: [{ permit: 'allow', text: 'unknown-clients' }] }, form });
	at(`${form}&step=0`);
	render(PoolNew);
	expect(screen.getByLabelText('High')).toHaveValue('10.5.0.20');
	expect(screen.getByLabelText('Permit 1 text')).toHaveValue('unknown-clients');
	await fireEvent.input(screen.getByLabelText('High'), { target: { value: '10.5.0.30' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Update step' }));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Update step' })).not.toBeDisabled());
	expect(get(batch)).toEqual([{ method: 'POST', path: '/v1/pools', body: { id: PL, subnet: SN, ranges: [{ low: '10.5.0.10', high: '10.5.0.30' }], permits: [{ permit: 'allow', text: 'unknown-clients' }] }, form }]);
	expect(goto).toHaveBeenCalledWith('/operations/batch');
});

const global = { options: [{ name: 'routers', op: 'option', value: '1' }], statements: [], other: [] };
it('option step on the Global page: the set row holds the queued value and op; Update replaces the op', async () => {
	mock({ 'GET /v1/global': () => Response.json(global, { headers: { ETag: '"g1"' } }) });
	queue({ ...other });
	const form = '/config/global/other?edit=option:domain-name-servers';
	queue({ method: 'PUT', path: '/v1/global/options/domain-name-servers', body: { value: '192.0.2.1', op: 'supersede' }, form });
	at('/config/global/other?edit=option:domain-name-servers&step=1', { tab: 'other' });
	// step is not in the form's own query: the page URL carries both
	render(Global);
	expect(await screen.findByLabelText('New option name')).toHaveValue('domain-name-servers');
	expect(screen.getByLabelText('New option value')).toHaveValue('192.0.2.1');
	expect(screen.getByLabelText('Op of new option')).toHaveValue('supersede');
	await fireEvent.input(screen.getByLabelText('New option value'), { target: { value: '192.0.2.2' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Update step' }));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Update step' })).not.toBeDisabled());
	expect(get(batch)[1]).toEqual({ method: 'PUT', path: '/v1/global/options/domain-name-servers', body: { value: '192.0.2.2', op: 'supersede' }, form });
	expect(goto).toHaveBeenCalledWith('/operations/batch');
});

it('statement step on the Global page holds the queued statement', async () => {
	mock({ 'GET /v1/global': () => Response.json(global, { headers: { ETag: '"g1"' } }) });
	const form = '/config/global/leases?edit=statement';
	queue({ method: 'POST', path: '/v1/global/statements', body: { statement: 'ddns-updates on' }, form });
	at('/config/global/leases?step=0', { tab: 'leases' });
	render(Global);
	expect(await screen.findByLabelText('New statement')).toHaveValue('ddns-updates on');
	await fireEvent.input(screen.getByLabelText('New statement'), { target: { value: 'ddns-updates off' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Update step' }));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Update step' })).not.toBeDisabled());
	expect(get(batch)).toEqual([{ method: 'POST', path: '/v1/global/statements', body: { statement: 'ddns-updates off' }, form }]);
});

for (const [form, opened, tab] of [
	['/config/global/statements?edit=statement', '/config/global/other?edit=statement&step=0', 'other'],
	['/settings/dhcp/leases?edit=statement', '/config/global/leases?edit=statement&step=0', 'leases']
]) {
	it(`a step queued from ${form.split('?')[0]} is still edited on Global settings`, async () => {
		mock({ 'GET /v1/global': () => Response.json(global, { headers: { ETag: '"g1"' } }) });
		queue({ method: 'POST', path: '/v1/global/statements', body: { statement: 'ddns-updates on' }, form });
		at(opened, { tab });
		render(Global);
		expect(await screen.findByLabelText('New statement')).toHaveValue('ddns-updates on');
	});
}

it('a statement edit step shows what it replaces and keeps replace on update', async () => {
	mock({ 'GET /v1/global': () => Response.json(global, { headers: { ETag: '"g1"' } }) });
	const form = '/config/global/leases?edit=statement';
	queue({ method: 'POST', path: '/v1/global/statements', body: { statement: 'ddns-updates on;', replace: 'ddns-updates off;' }, form });
	at('/config/global/leases?step=0', { tab: 'leases' });
	render(Global);
	expect(await screen.findByLabelText('New statement')).toHaveValue('ddns-updates on;');
	expect(screen.getByText('replaces')).toBeInTheDocument();
	expect(screen.getByText('ddns-updates off;')).toBeInTheDocument();
	await fireEvent.input(screen.getByLabelText('New statement'), { target: { value: 'ddns-updates on; ' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Update step' }));
	await waitFor(() => expect(screen.getByRole('button', { name: 'Update step' })).not.toBeDisabled());
	expect(get(batch)).toEqual([{ method: 'POST', path: '/v1/global/statements', body: { statement: 'ddns-updates on; ', replace: 'ddns-updates off;' }, form }]);
});

it('a PATCH step on a page that cannot fill from the body, whose GET is 404, explains itself with a link to /batch', async () => {
	mock({ [`GET /v1/subnets/${SN}`]: () => Response.json({ title: 'not found', status: 404 }, { status: 404, headers: { 'Content-Type': 'application/problem+json' } }) });
	queue({ method: 'PATCH', path: `/v1/subnets/${SN}`, body: { parent: 'group:g1' }, form: `/network/subnets/${SN}/general` });
	at(`/network/subnets/${SN}/general?step=0`, { id: SN, tab: 'general' });
	render(SubnetEntity);
	expect((await screen.findByRole('alert')).textContent).toBe('This step edits something that exists only in the batch; remove it on the Batch page and queue it again');
	expect(screen.getByRole('link', { name: 'Batch page' })).toHaveAttribute('href', '/operations/batch');
	expect(screen.queryByText('not found')).not.toBeInTheDocument();
});

it('a refused Update step: no navigation, queue unchanged, the problem shown', async () => {
	mock({ 'POST /v1/draft/batch/check': () => Response.json({ status: 422, title: 'Refused', errors: [{ path: 'operations[0]', code: 'x', message: 'bad pool' }] }, { status: 422, headers: { 'Content-Type': 'application/problem+json' } }) });
	const form = `/network/pools/new?subnet=${SN}`;
	const op = { method: 'POST', path: '/v1/pools', body: { id: PL, subnet: SN, ranges: [{ low: '10.5.0.10', high: '10.5.0.20' }] }, form } as const;
	queue({ ...op });
	at(`${form}&step=0`);
	render(PoolNew);
	await fireEvent.input(screen.getByLabelText('High'), { target: { value: '10.5.0.30' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Update step' }));
	expect(await screen.findByText(/bad pool/)).toBeInTheDocument();
	expect(get(batch)).toEqual([op]);
	expect(goto).not.toHaveBeenCalled();
});

it('canonicalForm maps old reservation forms to the tabbed pages and leaves others alone', () => {
	expect(canonicalForm(`/reservations/${NAS}?edit=option:routers`)).toBe(`/network/reservations/${NAS}/options?edit=option:routers`);
	expect(canonicalForm(`/reservations/${NAS}?edit=statement`)).toBe(`/network/reservations/${NAS}/statements?edit=statement`);
	expect(canonicalForm(`/reservations/${NAS}`)).toBe(`/network/reservations/${NAS}/general`);
	expect(canonicalForm('/reservations/new')).toBe('/network/reservations/new');
	expect(canonicalForm(`/network/subnets/${SN}/general`)).toBe(`/network/subnets/${SN}/general`);
	expect(canonicalForm(`/network/reservations/${NAS}/general`)).toBe(`/network/reservations/${NAS}/general`);
});

it('canonicalForm maps old subnet, pool and Global forms to the tabbed pages', () => {
	expect(canonicalForm(`/subnets/${SN}?edit=option:routers`)).toBe(`/network/subnets/${SN}/options?edit=option:routers`);
	expect(canonicalForm(`/subnets/${SN}?edit=statement`)).toBe(`/network/subnets/${SN}/statements?edit=statement`);
	expect(canonicalForm(`/subnets/${SN}`)).toBe(`/network/subnets/${SN}/general`);
	expect(canonicalForm('/subnets/new')).toBe('/network/subnets/new');
	expect(canonicalForm(`/pools/${PL}`)).toBe(`/network/pools/${PL}/general`);
	expect(canonicalForm(`/pools/${PL}?edit=option:routers`)).toBe(`/network/pools/${PL}/options?edit=option:routers`);
	expect(canonicalForm(`/network/pools/new?subnet=${SN}`)).toBe(`/network/pools/new?subnet=${SN}`);
	expect(canonicalForm('/global?edit=statement')).toBe('/config/global/other?edit=statement');
	expect(canonicalForm('/global?edit=option:routers')).toBe('/config/global/other?edit=option:routers');
	expect(canonicalForm('/global')).toBe('/config/global/server');
	expect(canonicalForm('/config/global/options?edit=option:routers')).toBe('/config/global/other?edit=option:routers');
	expect(canonicalForm('/config/global/statements?edit=statement')).toBe('/config/global/other?edit=statement');
	expect(canonicalForm('/settings/dhcp/leases?edit=statement')).toBe('/config/global/leases?edit=statement');
	expect(canonicalForm('/config/global/blocks?edit=block')).toBe('/config/global/blocks?edit=block');
});

it('canonicalForm maps old key, zone and option definition forms to /config', () => {
	const K = 'key=01a2421f-1f6d-7173-ac8f-e711a9bf8320';
	const Z = 'zone=01a2421f-1f6d-7173-ac8f-e711a9bf8322';
	const D = 'option-def=01a2421f-1f6d-7173-ac8f-e711a9bf8330';
	const S = 'option-space=01a2421f-1f6d-7173-ac8f-e711a9bf8340';
	expect(canonicalForm(`/keys/${K}`)).toBe(`/config/keys/${K}/general`);
	expect(canonicalForm('/keys/new')).toBe('/config/keys/new');
	expect(canonicalForm(`/zones/${Z}?x=1`)).toBe(`/config/zones/${Z}/general?x=1`);
	expect(canonicalForm('/zones/new')).toBe('/config/zones/new');
	expect(canonicalForm(`/option-defs/${D}`)).toBe(`/config/option-defs/${D}/general`);
	expect(canonicalForm('/option-defs/new')).toBe('/config/option-defs/new');
	expect(canonicalForm(`/option-defs/spaces/${S}`)).toBe(`/config/option-spaces/${S}/general`);
	expect(canonicalForm('/option-defs/spaces/new')).toBe('/config/option-spaces/new');
	expect(canonicalForm(`/config/keys/${K}/general`)).toBe(`/config/keys/${K}/general`);
});

it('a step queued with an old reservation form is still edited on the new page', async () => {
	mock({ [`GET /v1/reservations/${NAS}`]: () => Response.json(nas, { headers: { ETag: '"d1"' } }) });
	queue({ method: 'PATCH', path: `/v1/reservations/${NAS}`, body: { fixed_addresses: ['192.0.2.99'] }, form: `/reservations/${NAS}` });
	at(`/network/reservations/${NAS}/general?step=0`, { id: NAS, tab: 'general' });
	render(ResEntity);
	expect(await screen.findByLabelText('Fixed addresses')).toHaveValue('192.0.2.99');
});

it('finishStep keeps the secret when none is typed and replaces it when one is', async () => {
	const sent: { operations: { body?: { secret?: string } }[] }[] = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const p = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x').pathname;
		if (p === '/v1/draft/batch/check') {
			sent.push(await req.json());
			return Response.json({ step: 0, warnings: [] });
		}
		return Response.json({}, { headers: { ETag: '"d1"' } });
	});
	clear();
	queue({ method: 'POST', path: '/v1/keys', body: { name: 'k', algorithm: 'hmac-sha256', secret: 'ZXhhbXBsZS1vbmx5' }, form: '/config/keys/new' });
	const step = { n: 0, op: get(batch)[0], form: '/config/keys/new' };
	expect(await finishStep(step, { method: 'POST', path: '/v1/keys', body: { name: 'k2', algorithm: 'hmac-sha256' } })).toBeNull();
	expect(sent[0].operations[0].body?.secret).toBe('ZXhhbXBsZS1vbmx5');
	expect(forSending(get(batch)[0]).body).toMatchObject({ name: 'k2', secret: 'ZXhhbXBsZS1vbmx5' });
	const step2 = { n: 0, op: get(batch)[0], form: '/config/keys/new' };
	expect(await finishStep(step2, { method: 'POST', path: '/v1/keys', body: { name: 'k2', algorithm: 'hmac-sha256', secret: 'bmV3LXNlY3JldA' } })).toBeNull();
	expect(sent[1].operations[0].body?.secret).toBe('bmV3LXNlY3JldA');
});

it('block rows', () => {
	const of = (form: string) => ({ n: 0, op: { method: 'POST' as const, path: '/v1/global/blocks' }, form });
	expect(rowOf(of('/config/global/blocks?edit=block'))).toEqual({ kind: 'block' });
	expect(rowOf(of('/config/global/blocks?edit=block:if=01ab'))).toEqual({ kind: 'block', id: 'if=01ab' });
	const st: StepState = { kind: 'edit', step: of('/config/groups/x/blocks?edit=block') };
	expect(entityStep(st)).toBeNull();
	expect(rowStep(st)).toBe(st.step);
});
