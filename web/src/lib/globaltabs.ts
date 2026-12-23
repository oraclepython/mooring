/** The tabs of DHCP config › Global settings: the catalogue's sections, then Blocks. */
export const GLOBAL_SECTIONS = [
	{ key: 'server', label: 'Server behaviour' },
	{ key: 'leases', label: 'Leases' },
	{ key: 'ddns', label: 'Dynamic DNS' },
	{ key: 'logging', label: 'Logging' },
	{ key: 'other', label: 'Other global settings' }
] as const;
const TABS: string[] = [...GLOBAL_SECTIONS.map((s) => s.key), 'blocks'];

/** globalHref is the address of a Global settings tab. An old tab name (options, statements) or an unknown one opens
 * Server behaviour, or, for an edit or a queued step, Other, whose editors take any option or statement. */
export function globalHref(tab: string | undefined, search: string): string {
	const q = new URLSearchParams(search);
	const to = tab && TABS.includes(tab) ? tab : q.has('edit') || q.has('step') ? 'other' : 'server';
	return `/config/global/${to}` + search;
}
