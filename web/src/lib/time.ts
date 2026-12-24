import { get } from 'svelte/store';
import { mooring, type MooringState } from './stores/mooring';

/** The optional state argument lets a component pass `$mooring` so it re-renders when the setting changes. */
const utc = (m: MooringState | null | undefined) => (m === undefined ? get(mooring) : m)?.settings.time_display === 'utc';

// Times are always in the 24-hour format, 00:00 to 23:59, whatever the
// browser's locale: h23, because hour12: false may give 24:00.
const hm: Intl.DateTimeFormatOptions = { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' };

/** fmtTime formats a moment per the Interface setting: local time, or UTC with a " UTC" suffix. */
export function fmtTime(v: string | number | Date, m?: MooringState | null): string {
	const d = new Date(v);
	const o: Intl.DateTimeFormatOptions = { year: 'numeric', month: 'numeric', day: 'numeric', ...hm, second: '2-digit' };
	return utc(m) ? d.toLocaleString([], { ...o, timeZone: 'UTC' }) + ' UTC' : d.toLocaleString([], o);
}

/** fmtClock formats hh:mm (24 h) per the Interface setting. */
export function fmtClock(v: string | number | Date, m?: MooringState | null): string {
	const d = new Date(v);
	return utc(m) ? d.toLocaleTimeString([], { ...hm, timeZone: 'UTC' }) + ' UTC' : d.toLocaleTimeString([], hm);
}

/** fmtShort formats "Dec 10, 10:00" (24 h) per the Interface setting. */
export function fmtShort(v: string | number | Date, m?: MooringState | null): string {
	const d = new Date(v);
	const o: Intl.DateTimeFormatOptions = { month: 'short', day: 'numeric', ...hm };
	return utc(m) ? d.toLocaleString([], { ...o, timeZone: 'UTC' }) + ' UTC' : d.toLocaleString([], o);
}
