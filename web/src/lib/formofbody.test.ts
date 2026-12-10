import { expect, it } from 'vitest';
import { createBody, formOf, formOfBody, macOfBody, patchBody } from './reservation';
import { poolCreateBody, poolFormOf, poolFormOfBody } from './pool';
import { keyCreateBody, keyFormOf, keyFormOfBody, zoneCreateBody, zoneFormOf, zoneFormOfBody } from './keyzone';
import { defCreateBody, defFormOf, defFormOfBody, spaceCreateBody, spaceFormOf, spaceFormOfBody } from './optiondefs';

const rt = (b: Record<string, unknown>) => createBody(formOfBody(b), macOfBody(b));

it('reservation: createBody(formOfBody(b)) == b', () => {
	for (const b of [
		{ name: 'h1', mac: 'aa:bb:cc:00:00:01' },
		{ name: 'h2', mac: 'aa:bb:cc:00:00:02', client_id: '"\\000host"', fixed_addresses: ['192.0.2.1', '192.0.2.2'], parent: 'subnet:192.0.2.0_24' },
		{ name: 'h3', hardware: { type: 'token-ring', address: '00:11:22:33:44:55' } },
		{ name: 'h4' },
		{ name: 'n', ddns_hostname: 'd' }
	])
		expect(rt(b)).toEqual(b);
});

it('reservation: a queued patch is laid over the loaded form', () => {
	const orig = { name: 'nas', mac: 'aa:bb:cc:00:00:01', hardware: { type: 'ethernet', address: 'aa:bb:cc:00:00:01' }, fixed_addresses: ['192.0.2.21'], parent: 'global' };
	const f = formOfBody({ client_id: null, fixed_addresses: ['192.0.2.99'] }, formOf(orig as never));
	expect(f.mac).toBe('aa:bb:cc:00:00:01');
	expect(f.fixed).toBe('192.0.2.99');
	expect(patchBody(orig as never, f, macOfBody({}, true))).toEqual({ fixed_addresses: ['192.0.2.99'] });
	expect(macOfBody({ hardware: { type: 'fddi', address: '1' } }, true)).toBe(false);
	expect(macOfBody({ mac: 'x' }, false)).toBe(true);
});

it('pool, key, zone, space and definition: create bodies round trip', () => {
	const p = { ranges: [{ low: '192.0.2.10', high: '192.0.2.20' }, { low: '192.0.2.30' }], permits: [{ permit: 'allow', members_of: 'class=01a2421f-1f6d-7173-ac8f-e711a9bf8330' }, { permit: 'deny', text: 'unknown-clients' }], failover_peer: 'failover-peer=01a2421f-1f6d-7173-ac8f-e711a9bf8340' };
	expect(poolCreateBody(poolFormOfBody(p, poolFormOf(null)))).toEqual(p);
	expect(keyCreateBody(keyFormOfBody({ name: 'k', algorithm: 'hmac-sha512' }, keyFormOf(null)))).toEqual({ name: 'k', algorithm: 'hmac-sha512' });
	const z = { name: 'example.org', primary: ['192.0.2.1'], secondary: ['192.0.2.2', '192.0.2.3'], key: 'k' };
	expect(zoneCreateBody(zoneFormOfBody(z, zoneFormOf(null)))).toEqual(z);
	const s = { name: 'sp', code_width: 1, length_width: 1, hash_size: 5 };
	expect(spaceCreateBody(spaceFormOfBody(s, spaceFormOf(null)))).toEqual(s);
	const d = { space: 'dhcp', name: 'custom', code: 224, format: 'text' };
	expect(defCreateBody(defFormOfBody(d, defFormOf(null)))).toEqual(d);
});

it('reservation: a bare client_id name is sent as typed', () => {
	const b = { name: 'h9', mac: 'aa:bb:cc:00:00:09', client_id: 'adciphone16promax' };
	expect(rt(b)).toEqual(b);
});
