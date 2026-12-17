import { afterEach, expect, it } from 'vitest';
import { mooring } from './stores/mooring';
import { fmtTime } from './time';

const set = (time_display: 'local' | 'utc') => mooring.set({ settings: { time_display } } as never);
afterEach(() => mooring.set(null));

it('utc ends with UTC and shows the UTC hour', () => {
	set('utc');
	const s = fmtTime('2026-12-10T10:00:00Z');
	expect(s.endsWith(' UTC')).toBe(true);
	expect(s).toContain('10:00');
});
it('local equals toLocaleString', () => {
	set('local');
	expect(fmtTime('2026-12-10T10:00:00Z')).toBe(new Date('2026-12-10T10:00:00Z').toLocaleString());
});
it('not loaded behaves as local', () => {
	expect(fmtTime('2026-12-10T10:00:00Z')).toBe(new Date('2026-12-10T10:00:00Z').toLocaleString());
});
