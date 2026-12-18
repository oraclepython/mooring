import { expect, it } from 'vitest';
import { AREAS, activeTab, areaOf } from './areas';

it('maps paths to areas', () => {
	expect(areaOf('/')).toBe('overview');
	expect(areaOf('/network/leases')).toBe('network');
	expect(areaOf('/reservations/abc')).toBe('network');
	expect(areaOf('/subnets/new')).toBe('network');
	expect(areaOf('/draft/test')).toBe('operations');
	expect(areaOf('/draft/diff')).toBe('operations');
	expect(areaOf('/lifecycle')).toBe('monitoring');
	expect(areaOf('/global')).toBe('config');
	expect(areaOf('/nonsense')).toBe('overview');
});
it('puts /config/global/... in the config area with Global active', () => {
	expect(areaOf('/config/global/options')).toBe('config');
	const cfg = AREAS.find((a) => a.key === 'config')!;
	expect(activeTab(cfg, '/config/global/options')).toBe('/config/global');
	expect(activeTab(cfg, '/global')).toBe('/config/global');
	expect(cfg.tabs[0].href).toBe('/config/global');
});
it('has the six areas, settings last', () => {
	expect(AREAS.map((a) => a.key)).toEqual(['overview', 'network', 'config', 'operations', 'monitoring', 'settings']);
	expect(AREAS.at(-1)?.bottom).toBe(true);
});
it('picks the active tab', () => {
	const net = AREAS.find((a) => a.key === 'network')!;
	expect(activeTab(net, '/network/leases')).toBe('/network/leases');
	expect(activeTab(net, '/reservations/abc')).toBe('/network/reservations');
	const ops = AREAS.find((a) => a.key === 'operations')!;
	expect(activeTab(ops, '/draft/test')).toBe('/draft/diff');
	expect(activeTab(ops, '/deployments/d1')).toBe('/deployments');
});

it('puts /config/classes and /config/subclasses in the config area with Classes active', () => {
	const cfg = AREAS.find((a) => a.key === 'config')!;
	expect(cfg.tabs.map((t) => t.href).slice(0, 3)).toEqual(['/config/global', '/config/classes', '/config/groups']);
	expect(areaOf('/config/subclasses/x/general')).toBe('config');
	expect(activeTab(cfg, '/config/subclasses/x/general')).toBe('/config/classes');
	expect(activeTab(cfg, '/config/classes/x/subclasses')).toBe('/config/classes');
});

it('the DHCP config tabs are final and the old paths still highlight them', () => {
	const cfg = AREAS.find((a) => a.key === 'config')!;
	expect(cfg.tabs.map((t) => [t.label, t.href])).toEqual([
		['Global', '/config/global'],
		['Classes', '/config/classes'],
		['Groups', '/config/groups'],
		['Option definitions', '/config/option-defs'],
		['Keys', '/config/keys'],
		['Zones', '/config/zones'],
		['Failover peers', '/config/failover-peers'],
		['Comments', '/comments']
	]);
	expect(activeTab(cfg, '/config/option-spaces/x/definitions')).toBe('/config/option-defs');
	expect(activeTab(cfg, '/config/option-defs/x/general')).toBe('/config/option-defs');
	expect(activeTab(cfg, '/config/keys/x/general')).toBe('/config/keys');
	expect(activeTab(cfg, '/config/zones')).toBe('/config/zones');
	for (const p of ['/keys', '/keys/x', '/zones/new', '/option-defs', '/option-defs/spaces/x']) expect(areaOf(p)).toBe('config');
});

it('Settings has DHCP server, Mooring, Host lifecycle and Account; /settings/dhcp/... highlights DHCP server', () => {
	const s = AREAS.find((a) => a.key === 'settings')!;
	expect(s.tabs.map((t) => [t.label, t.href])).toEqual([
		['DHCP server', '/settings/dhcp'],
		['Mooring', '/settings/mooring'],
		['Host lifecycle', '/lifecycle'],
		['Account', '/settings/account']
	]);
	expect(areaOf('/settings/dhcp/leases')).toBe('settings');
	expect(areaOf('/settings')).toBe('settings');
	expect(areaOf('/lifecycle')).toBe('monitoring');
	expect(activeTab(s, '/settings/dhcp/ddns')).toBe('/settings/dhcp');
});

it('Operations has Revisions before Drift and Monitoring starts with Live log', () => {
	const o = AREAS.find((a) => a.key === 'operations')!;
	expect(o.tabs.map((t) => [t.label, t.href])).toEqual([
		['Draft', '/draft/diff'],
		['Batch', '/batch'],
		['Deploy', '/deploy'],
		['Deployments', '/deployments'],
		['Revisions', '/operations/revisions'],
		['Drift', '/drift']
	]);
	const m = AREAS.find((a) => a.key === 'monitoring')!;
	expect(m.tabs.map((t) => [t.label, t.href]).slice(0, 2)).toEqual([
		['Live log', '/monitoring/log'],
		['DHCP events', '/events']
	]);
	expect(areaOf('/operations/revisions')).toBe('operations');
	expect(areaOf('/monitoring/log')).toBe('monitoring');
});
