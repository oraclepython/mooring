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
