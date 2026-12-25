import { expect, it } from 'vitest';
import { AREAS, activeTab, areaOf } from './areas';

it('maps paths to areas', () => {
	expect(areaOf('/')).toBe('overview');
	expect(areaOf('/network/leases')).toBe('network');
	expect(areaOf('/reservations/abc')).toBe('network');
	expect(areaOf('/subnets/new')).toBe('network');
	expect(areaOf('/operations/draft/test')).toBe('operations');
	expect(areaOf('/operations/draft/diff')).toBe('operations');
	expect(areaOf('/monitoring/lifecycle')).toBe('monitoring');
	expect(areaOf('/global')).toBe('config');
	expect(areaOf('/operations/drift')).toBe('operations');
	expect(areaOf('/config/comments')).toBe('config');
	expect(areaOf('/nonsense')).toBe('overview');
});
it('puts /config/global/... in the config area with Global settings active', () => {
	expect(areaOf('/config/global/leases')).toBe('config');
	const cfg = AREAS.find((a) => a.key === 'config')!;
	expect(activeTab(cfg, '/config/global/leases')).toBe('/config/global');
	expect(activeTab(cfg, '/global')).toBe('/config/global');
	expect(cfg.tabs[0].href).toBe('/config/global');
});
it('has the six areas: DHCP config above Network, settings last', () => {
	expect(AREAS.map((a) => a.key)).toEqual(['overview', 'config', 'network', 'operations', 'monitoring', 'settings']);
	expect(AREAS.at(-1)?.bottom).toBe(true);
});
it('picks the active tab', () => {
	const net = AREAS.find((a) => a.key === 'network')!;
	expect(activeTab(net, '/network/leases')).toBe('/network/leases');
	expect(activeTab(net, '/reservations/abc')).toBe('/network/reservations');
	const ops = AREAS.find((a) => a.key === 'operations')!;
	expect(activeTab(ops, '/operations/draft/test')).toBe('/operations/draft/diff');
	expect(activeTab(ops, '/operations/deployments/d1')).toBe('/operations/deployments');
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
		['Global settings', '/config/global'],
		['Classes', '/config/classes'],
		['Groups', '/config/groups'],
		['Option definitions', '/config/option-defs'],
		['Keys', '/config/keys'],
		['Zones', '/config/zones'],
		['Failover peers', '/config/failover-peers'],
		['Comments', '/config/comments']
	]);
	expect(activeTab(cfg, '/config/option-spaces/x/definitions')).toBe('/config/option-defs');
	expect(activeTab(cfg, '/config/option-defs/x/general')).toBe('/config/option-defs');
	expect(activeTab(cfg, '/config/keys/x/general')).toBe('/config/keys');
	expect(activeTab(cfg, '/config/zones')).toBe('/config/zones');
	for (const p of ['/keys', '/keys/x', '/zones/new', '/option-defs', '/option-defs/spaces/x']) expect(areaOf(p)).toBe('config');
});

it('Settings has Mooring and Account only; the DHCP server settings are in DHCP config', () => {
	const s = AREAS.find((a) => a.key === 'settings')!;
	expect(s.tabs.map((t) => [t.label, t.href])).toEqual([
		['Mooring', '/settings/mooring'],
		['Account', '/settings/account']
	]);
	expect(areaOf('/settings')).toBe('settings');
	expect(areaOf('/monitoring/lifecycle')).toBe('monitoring');
});

it('Operations has Revisions before Drift and Monitoring starts with Live log', () => {
	const o = AREAS.find((a) => a.key === 'operations')!;
	expect(o.tabs.map((t) => [t.label, t.href])).toEqual([
		['Draft', '/operations/draft/diff'],
		['Batch', '/operations/batch'],
		['Deploy', '/operations/deploy'],
		['Deployments', '/operations/deployments'],
		['Revisions', '/operations/revisions'],
		['Drift', '/operations/drift'],
		['Activity', '/operations/activity']
	]);
	const m = AREAS.find((a) => a.key === 'monitoring')!;
	expect(m.tabs.map((t) => [t.label, t.href]).slice(0, 2)).toEqual([
		['Live log', '/monitoring/log'],
		['DHCP events', '/monitoring/events']
	]);
	expect(areaOf('/operations/revisions')).toBe('operations');
	expect(areaOf('/operations/activity/op-1')).toBe('operations');
	expect(activeTab(o, '/operations/activity/op-1')).toBe('/operations/activity');
	expect(areaOf('/monitoring/log')).toBe('monitoring');
});

it('a screen is reached from one menu only: every tab opens its own area, and none is listed twice', () => {
	for (const a of AREAS) for (const t of a.tabs) expect(areaOf(t.href), `${a.label} › ${t.label}`).toBe(a.key);
	const hrefs = AREAS.flatMap((a) => a.tabs.map((t) => t.href));
	expect(new Set(hrefs).size).toBe(hrefs.length);
});
