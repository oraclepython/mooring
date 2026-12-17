import { get } from 'svelte/store';
import { mooring, type MooringState } from './stores/mooring';

/** The optional state argument lets a component pass `$mooring` so it re-renders when the setting changes. */
const utc = (m: MooringState | null | undefined) => (m === undefined ? get(mooring) : m)?.settings.time_display === 'utc';

/** fmtTime formats a moment per the Interface setting: local time, or UTC with a " UTC" suffix. */
export function fmtTime(v: string | number | Date, m?: MooringState | null): string {
	const d = new Date(v);
	return utc(m) ? d.toLocaleString(undefined, { timeZone: 'UTC' }) + ' UTC' : d.toLocaleString();
}

/** fmtClock formats hh:mm (24 h) per the Interface setting. */
export function fmtClock(v: string | number | Date, m?: MooringState | null): string {
	const d = new Date(v);
	const o: Intl.DateTimeFormatOptions = { hour: '2-digit', minute: '2-digit', hour12: false };
	return utc(m) ? d.toLocaleTimeString([], { ...o, timeZone: 'UTC' }) + ' UTC' : d.toLocaleTimeString([], o);
}

/** fmtShort formats "Dec 10, 10:00" (24 h) per the Interface setting. */
export function fmtShort(v: string | number | Date, m?: MooringState | null): string {
	const d = new Date(v);
	const o: Intl.DateTimeFormatOptions = { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false };
	return utc(m) ? d.toLocaleString([], { ...o, timeZone: 'UTC' }) + ' UTC' : d.toLocaleString([], o);
}
