import { get } from 'svelte/store';
import { mooring, type MooringState } from './stores/mooring';

/** The optional state argument lets a component pass `$mooring` so it re-renders when the setting changes. */
const utc = (m: MooringState | null | undefined) => (m === undefined ? get(mooring) : m)?.settings.time_display === 'utc';

// Dates and times look the same in every browser locale: "05 Jan 2027, 08:07:05 EST",
// 24-hour, days and hours padded with a 0, always with the timezone. They are for reading only: order
// lists by the moment itself, never by this text.
const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const two = (n: number) => String(n).padStart(2, '0');

// zoneOf names the browser's timezone on d's day. Which zones have a short name
// depends on the locale asked; "GMT+9" when none of these has one.
function zoneOf(d: Date): string {
	const names = ['en-US', 'en-GB', 'en-AU'].map((l) => new Intl.DateTimeFormat(l, { timeZoneName: 'short' }).formatToParts(d).find((p) => p.type === 'timeZoneName')?.value ?? '');
	return names.find((n) => /^[A-Z]+$/.test(n)) ?? names[0];
}

function parts(v: string | number | Date, m?: MooringState | null) {
	const d = new Date(v);
	if (Number.isNaN(d.getTime())) return null;
	return utc(m)
		? { date: `${two(d.getUTCDate())} ${months[d.getUTCMonth()]} ${d.getUTCFullYear()}`, clock: `${two(d.getUTCHours())}:${two(d.getUTCMinutes())}`, seconds: two(d.getUTCSeconds()), zone: 'UTC' }
		: { date: `${two(d.getDate())} ${months[d.getMonth()]} ${d.getFullYear()}`, clock: `${two(d.getHours())}:${two(d.getMinutes())}`, seconds: two(d.getSeconds()), zone: zoneOf(d) };
}
const unknown = 'unknown time';

/** fmtTime formats a moment per the Interface setting: local time or UTC, with the timezone. */
export function fmtTime(v: string | number | Date, m?: MooringState | null): string {
	const p = parts(v, m);
	return p ? `${p.date}, ${p.clock}:${p.seconds} ${p.zone}` : unknown;
}

/** fmtClock formats "08:07 EST" per the Interface setting. */
export function fmtClock(v: string | number | Date, m?: MooringState | null): string {
	const p = parts(v, m);
	return p ? `${p.clock} ${p.zone}` : unknown;
}

/** fmtShort formats "05 Jan 2027, 08:07 EST" per the Interface setting. */
export function fmtShort(v: string | number | Date, m?: MooringState | null): string {
	const p = parts(v, m);
	return p ? `${p.date}, ${p.clock} ${p.zone}` : unknown;
}
