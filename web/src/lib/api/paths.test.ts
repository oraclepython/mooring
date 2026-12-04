import { expect, it } from 'vitest';
import { subnetKey, subnetPath, poolPath, idPath } from './paths';

it('subnetKey mirrors model.SubnetKey', () => {
	expect(subnetKey({ network: '10.5.0.0/24' })).toBe('10.5.0.0_24');
	expect(subnetKey({ network: '192.0.2.0/24', netmask: null })).toBe('192.0.2.0_24');
	expect(subnetKey({ network: '10.0.0.0', netmask: '255.0.255.0' })).toBe('10.0.0.0_255.0.255.0');
});
it('paths encode each segment', () => {
	expect(subnetPath('10.5.0.0_24')).toBe('/v1/subnets/10.5.0.0_24');
	expect(subnetPath('10.0.0.0_255.0.255.0')).toBe('/v1/subnets/10.0.0.0_255.0.255.0');
	expect(poolPath('192.0.2.0_24', '192.168.35.10-192.168.35.20')).toBe('/v1/subnets/192.0.2.0_24/pools/192.168.35.10-192.168.35.20');
	expect(poolPath('a b', 'x/y')).toBe('/v1/subnets/a%20b/pools/x%2Fy');
});

it('idPath passes an entity id and refuses anything else', () => {
	const id = 'host=01a24152-7c3e-7a10-9f2b-5d8e1c0acafe';
	expect(idPath(id)).toBe(id);
	expect(() => idPath('dcasus')).toThrow('not an entity id');
	expect(() => idPath('host=ABC/../x')).toThrow('not an entity id');
});
