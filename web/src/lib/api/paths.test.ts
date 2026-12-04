import { expect, it } from 'vitest';
import { idPath } from './paths';

it('idPath passes an entity id and refuses anything else', () => {
	const id = 'host=01a24152-7c3e-7a10-9f2b-5d8e1c0acafe';
	expect(idPath(id)).toBe(id);
	expect(idPath('subnet=01a24152-7c3e-7a10-9f2b-5d8e1c0acafe')).toBe('subnet=01a24152-7c3e-7a10-9f2b-5d8e1c0acafe');
	expect(() => idPath('dcasus')).toThrow('not an entity id');
	expect(() => idPath('10.5.0.0_24')).toThrow('not an entity id');
	expect(() => idPath('host=ABC/../x')).toThrow('not an entity id');
});
