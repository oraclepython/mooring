export type ListQuery = { filters: Record<string, string>; offset: number; limit: number };

const num = (v: string | null, def: number, min: number): number => {
	if (v === null || !/^\d+$/.test(v)) return def;
	const n = Number(v);
	return n >= min ? n : def;
};

/** readQuery reads the named filters, offset and limit from a URL; bad numbers fall back to offset 0 / limit defLimit (25). */
export function readQuery(url: { searchParams: { get(name: string): string | null } }, names: string[], defLimit = 25): ListQuery {
	const filters: Record<string, string> = {};
	for (const n of names) {
		const v = url.searchParams.get(n);
		if (v) filters[n] = v;
	}
	return { filters, offset: num(url.searchParams.get('offset'), 0, 0), limit: Math.min(num(url.searchParams.get('limit'), defLimit, 1), 500) };
}

/** writeQuery builds the query string ('' or '?a=b'); empty values, offset 0 and a limit equal to defLimit (25) are left out. */
export function writeQuery(filters: Record<string, string>, offset: number, limit: number, defLimit = 25): string {
	const p = new URLSearchParams();
	for (const [k, v] of Object.entries(filters)) if (v) p.set(k, v);
	if (offset > 0) p.set('offset', String(offset));
	if (limit !== defLimit) p.set('limit', String(limit));
	const s = p.toString();
	return s ? '?' + s : '';
}

/** exportHref is the same-origin download link of a list's export: the format plus the applied filters (never offset or limit). */
export function exportHref(path: string, format: 'csv' | 'conf', filters: Record<string, string>): string {
	return '/api/v1/' + path + '/export?' + new URLSearchParams({ format, ...Object.fromEntries(Object.entries(filters).filter(([k]) => k !== 'format')) }).toString();
}

/** listFrom is the query string ('' or '?…') of the list a detail page was opened from: ?from= parsed and written again, never taken as it is. */
export function listFrom(url: { searchParams: { get(name: string): string | null } }, names: string[], defLimit: number): string {
	const from = url.searchParams.get('from');
	if (!from || from.length > 500) return '';
	const q = readQuery({ searchParams: new URLSearchParams(from) }, names, defLimit);
	return writeQuery(q.filters, q.offset, q.limit, defLimit);
}
