import { expect, it } from 'vitest';
import { load as keys } from '../keys/+page';
import { load as keysNew } from '../keys/new/+page';
import { load as keyId } from '../keys/[id]/+page';
import { load as zones } from '../zones/+page';
import { load as zoneId } from '../zones/[id]/+page';
import { load as defs } from '../option-defs/+page';
import { load as defNew } from '../option-defs/new/+page';
import { load as defId } from '../option-defs/[id]/+page';
import { load as spaceNew } from '../option-defs/spaces/new/+page';
import { load as spaceId } from '../option-defs/spaces/[id]/+page';
import { load as global } from '../global/+page';
import { load as cfgGlobal } from './global/+page';
import { load as cfgTab } from './global/[tab]/+page';
import { load as settings } from '../settings/+page';
import { load as dhcp } from '../settings/dhcp/+page';
import { load as dhcpSection } from '../settings/dhcp/[section]/+page';

const go = (fn: (a: never) => unknown, arg: unknown) => {
	try {
		fn(arg as never);
	} catch (e) {
		const r = e as { status: number; location: string };
		return [r.status, r.location];
	}
	return null;
};
const u = (s: string) => new URL('http://x' + s);

it('old key, zone and option definition URLs redirect, keeping the query', () => {
	expect(go(keys, { url: u('/keys') })).toEqual([307, '/config/keys']);
	expect(go(keysNew, { url: u('/keys/new?step=2') })).toEqual([307, '/config/keys/new?step=2']);
	expect(go(keyId, { params: { id: 'key=a' }, url: u('/keys/key=a?step=1') })).toEqual([307, '/config/keys/key=a/general?step=1']);
	expect(go(zones, { url: u('/zones') })).toEqual([307, '/config/zones']);
	expect(go(zoneId, { params: { id: 'zone=a' }, url: u('/zones/zone=a') })).toEqual([307, '/config/zones/zone=a/general']);
	expect(go(defs, { url: u('/option-defs') })).toEqual([307, '/config/option-defs']);
	expect(go(defNew, { url: u('/option-defs/new?step=0') })).toEqual([307, '/config/option-defs/new?step=0']);
	expect(go(defId, { params: { id: 'option-def=a' }, url: u('/option-defs/option-def=a') })).toEqual([307, '/config/option-defs/option-def=a/general']);
	expect(go(spaceNew, { url: u('/option-defs/spaces/new') })).toEqual([307, '/config/option-spaces/new']);
	expect(go(spaceId, { params: { id: 'option-space=a' }, url: u('/option-defs/spaces/option-space=a?step=3') })).toEqual([307, '/config/option-spaces/option-space=a/general?step=3']);
});

it('every old address of the global settings opens DHCP config › Global settings', () => {
	expect(go(global, { url: u('/global') })).toEqual([307, '/config/global/server']);
	expect(go(global, { url: u('/global?edit=statement&step=1') })).toEqual([307, '/config/global/other?edit=statement&step=1']);
	expect(go(cfgGlobal, { url: u('/config/global') })).toEqual([307, '/config/global/server']);
	expect(go(cfgTab, { params: { tab: 'options' }, url: u('/config/global/options') })).toEqual([307, '/config/global/server']);
	expect(go(cfgTab, { params: { tab: 'options' }, url: u('/config/global/options?edit=option:routers&step=2') })).toEqual([307, '/config/global/other?edit=option:routers&step=2']);
	expect(go(cfgTab, { params: { tab: 'statements' }, url: u('/config/global/statements?step=0') })).toEqual([307, '/config/global/other?step=0']);
	for (const tab of ['server', 'leases', 'ddns', 'logging', 'other', 'blocks']) expect(go(cfgTab, { params: { tab }, url: u(`/config/global/${tab}`) })).toBeNull();
	expect(go(dhcp, { url: u('/settings/dhcp') })).toEqual([307, '/config/global/server']);
	expect(go(dhcpSection, { params: { section: 'leases' }, url: u('/settings/dhcp/leases?edit=statement&step=1') })).toEqual([307, '/config/global/leases?edit=statement&step=1']);
	expect(go(dhcpSection, { params: { section: 'nope' }, url: u('/settings/dhcp/nope') })).toEqual([307, '/config/global/server']);
	expect(go(settings, { url: u('/settings') })).toEqual([307, '/settings/mooring/interface']);
});
