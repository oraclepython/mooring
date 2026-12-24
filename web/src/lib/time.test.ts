import { afterEach, describe, expect, it, vi } from 'vitest';
import { mooring } from './stores/mooring';
import { fmtClock, fmtShort, fmtTime } from './time';

const set = (time_display: 'local' | 'utc') => mooring.set({ settings: { time_display } } as never);
afterEach(() => {
	mooring.set(null);
	vi.restoreAllMocks();
});

it('utc ends with UTC and shows the UTC hour', () => {
	set('utc');
	const s = fmtTime('2026-12-10T10:00:00Z');
	expect(s.endsWith(' UTC')).toBe(true);
	expect(s).toContain('10:00');
});

/** inLocale makes the browser's default locale l. */
function inLocale(l: string) {
	const time = Date.prototype.toLocaleTimeString;
	const both = Date.prototype.toLocaleString;
	const of = (v: unknown) => (v === undefined || (Array.isArray(v) && v.length === 0) ? l : v) as string;
	vi.spyOn(Date.prototype, 'toLocaleTimeString').mockImplementation(function (this: Date, a?: unknown, o?: unknown) {
		return time.call(this, of(a), o as Intl.DateTimeFormatOptions);
	});
	vi.spyOn(Date.prototype, 'toLocaleString').mockImplementation(function (this: Date, a?: unknown, o?: unknown) {
		return both.call(this, of(a), o as Intl.DateTimeFormatOptions);
	});
}
const at = (h: number, m: number) => new Date(2026, 11, 10, h, m, 5); // browser time
const atUTC = (h: number, m: number) => new Date(Date.UTC(2026, 11, 10, h, m, 5));

// Dan's rule: times are always in the 24-hour format.
describe.each(['en-US', 'en-GB', 'en-CA', 'hi-IN', 'ar-EG', 'ko-KR', 'de-DE'])('24-hour times in %s', (l) => {
	it.each(['local', 'utc'] as const)('%s', (display) => {
		inLocale(l);
		set(display);
		const when = display === 'utc' ? atUTC : at;
		const digits = (s: string) => s.replace(/[\u0660-\u0669]/g, (c) => String(c.charCodeAt(0) - 0x660));
		for (const f of [fmtTime, fmtClock, fmtShort]) {
			expect(digits(f(when(20, 7)))).toContain('20:07');
			expect(digits(f(when(0, 7)))).toContain('00:07');
			expect(digits(f(when(12, 7)))).toContain('12:07');
			expect(f(when(20, 7))).not.toMatch(/[ap]\.?\s?m\b/i);
		}
	});
});
it('shows the date and the seconds, and local time before the settings load', () => {
	inLocale('en-US');
	expect(fmtTime(at(20, 7))).toBe('12/10/2026, 20:07:05');
});

it('time.ts is the only place that formats a time', () => {
	const files = import.meta.glob(['/src/**/*.{ts,svelte}', '!/src/**/*.test.ts', '!/src/lib/time.ts'], { query: '?raw', import: 'default', eager: true }) as Record<string, string>;
	expect(Object.keys(files).length).toBeGreaterThan(50);
	const own = Object.entries(files).filter(([, text]) => /toLocale(Time|Date)?String|DateTimeFormat|toTimeString/.test(text));
	expect(own.map(([name]) => name)).toEqual([]);
});
