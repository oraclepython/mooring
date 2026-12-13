import { expect, it } from 'vitest';
import { entityRoute, idPath } from './paths';

it('idPath passes an entity id and refuses anything else', () => {
	const id = 'host=01a24152-7c3e-7a10-9f2b-5d8e1c0acafe';
	expect(idPath(id)).toBe(id);
	expect(idPath('subnet=01a24152-7c3e-7a10-9f2b-5d8e1c0acafe')).toBe('subnet=01a24152-7c3e-7a10-9f2b-5d8e1c0acafe');
	expect(() => idPath('dcasus')).toThrow('not an entity id');
	expect(() => idPath('10.5.0.0_24')).toThrow('not an entity id');
	expect(() => idPath('host=ABC/../x')).toThrow('not an entity id');
});

it('entityRoute maps an entity id to its page, or null', () => {
	const u = '01a24152-7c3e-7a10-9f2b-5d8e1c0acafe';
	expect(entityRoute(`host=${u}`)).toBe(`/network/reservations/host=${u}/general`);
	expect(entityRoute(`subnet=${u}`)).toBe(`/network/subnets/subnet=${u}/general`);
	expect(entityRoute(`pool=${u}`)).toBe(`/network/pools/pool=${u}/general`);
	expect(entityRoute(`key=${u}`)).toBe(`/config/keys/key=${u}/general`);
	expect(entityRoute(`zone=${u}`)).toBe(`/config/zones/zone=${u}/general`);
	expect(entityRoute(`option-def=${u}`)).toBe(`/config/option-defs/option-def=${u}/general`);
	expect(entityRoute(`option-space=${u}`)).toBe(`/config/option-spaces/option-space=${u}/general`);
	expect(entityRoute(`group=${u}`)).toBe(`/config/groups/group=${u}/general`);
	expect(entityRoute(`class=${u}`)).toBe(`/config/classes/class=${u}/general`);
	expect(entityRoute(`subclass=${u}`)).toBe(`/config/subclasses/subclass=${u}/general`);
	expect(entityRoute(`failover-peer=${u}`)).toBe(`/config/failover-peers/failover-peer=${u}/general`);
	expect(entityRoute(`shared-network=${u}`)).toBe(`/network/shared-networks/shared-network=${u}/general`);
	expect(entityRoute(`lease=${u}`)).toBeNull();
	expect(entityRoute('dcasus')).toBeNull();
	expect(entityRoute(undefined)).toBeNull();
});
