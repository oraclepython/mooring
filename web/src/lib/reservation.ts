import type { components } from './api/schema';

type Reservation = components['schemas']['Reservation'];

/** ResForm is what the reservation form edits: plain strings, as typed. */
export type ResForm = { name: string; mac: string; hwType: string; hwAddress: string; clientId: string; ddns: string; ddnsExpr: string; fixed: string; parent: string };

/** The form shows MAC for ethernet or no hardware; another type shows type + address. */
export const macMode = (r: Reservation | null): boolean => !r?.hardware || r.hardware.type === 'ethernet';

export function formOf(r: Reservation | null): ResForm {
	return {
		name: r?.name ?? '',
		mac: r?.mac ?? '',
		hwType: r?.hardware?.type ?? 'ethernet',
		hwAddress: r?.hardware?.address ?? '',
		clientId: r?.client_id ?? '',
		ddns: typeof r?.ddns_hostname === 'string' ? r.ddns_hostname : '',
		ddnsExpr: typeof r?.ddns_hostname === 'object' && r.ddns_hostname ? (r.ddns_hostname.expression ?? '') : '',
		fixed: (r?.fixed_addresses ?? []).join(', '),
		parent: r?.parent ?? ''
	};
}

/** splitAddresses splits the typed text on commas and spaces (display parsing; the API validates). */
export const splitAddresses = (s: string): string[] => s.split(/[\s,]+/).filter(Boolean);

type Body = Record<string, unknown>;

/** createBody holds the filled fields only. */
export function createBody(f: ResForm, mac: boolean): Body {
	const b: Body = { name: f.name.trim() };
	if (mac) {
		if (f.mac.trim()) b.mac = f.mac.trim();
	} else if (f.hwAddress.trim()) b.hardware = { type: f.hwType, address: f.hwAddress.trim() };
	if (f.clientId.trim()) b.client_id = f.clientId.trim();
	if (f.ddns.trim()) b.ddns_hostname = f.ddns.trim();
	const fx = splitAddresses(f.fixed);
	if (fx.length) b.fixed_addresses = fx;
	if (f.parent.trim()) b.parent = f.parent.trim();
	return b;
}

/** patchBody holds only the fields that differ from the loaded reservation; mac and hardware are never both sent.
 * mac says which one the form is showing; switching sends the new one only (the API replaces the other). */
export function patchBody(orig: Reservation, f: ResForm, mac: boolean = macMode(orig)): Body {
	const was = formOf(orig);
	const b: Body = {};
	if (f.name.trim() !== was.name) b.name = f.name.trim();
	const switched = mac !== macMode(orig);
	if (mac) {
		if (switched ? f.mac.trim() : f.mac.trim() !== was.mac) b.mac = f.mac.trim() || null;
	} else if (switched ? f.hwAddress.trim() : f.hwType !== was.hwType || f.hwAddress.trim() !== was.hwAddress) {
		b.hardware = f.hwAddress.trim() ? { type: f.hwType, address: f.hwAddress.trim() } : null;
	}
	if (f.clientId.trim() !== was.clientId) b.client_id = f.clientId.trim() || null;
	if (!was.ddnsExpr && f.ddns.trim() !== was.ddns) b.ddns_hostname = f.ddns.trim() || null;
	const fx = splitAddresses(f.fixed);
	if (fx.join(',') !== (orig.fixed_addresses ?? []).join(',')) b.fixed_addresses = fx;
	if (f.parent.trim() && f.parent.trim() !== was.parent) b.parent = f.parent.trim();
	return b;
}

const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const strs = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : []);

/** formOfBody is the inverse of createBody/patchBody: the form a queued body was made from, laid over base
 * (the loaded reservation's form for a PATCH step; a null value clears the field). */
export function formOfBody(b: Body, base: ResForm = formOf(null)): ResForm {
	const f = { ...base };
	if ('name' in b) f.name = str(b.name);
	if ('mac' in b) f.mac = str(b.mac);
	const hw = b.hardware as { type?: unknown; address?: unknown } | null | undefined;
	if ('hardware' in b) {
		f.hwType = str(hw?.type) || f.hwType;
		f.hwAddress = str(hw?.address);
	}
	if ('client_id' in b) f.clientId = str(b.client_id);
	if ('ddns_hostname' in b) f.ddns = str(b.ddns_hostname);
	if ('fixed_addresses' in b) f.fixed = strs(b.fixed_addresses).join(', ');
	if ('parent' in b) f.parent = str(b.parent);
	return f;
}

/** macOfBody says whether the form shows MAC or other hardware for a queued body; wasMac is the loaded one's mode. */
export function macOfBody(b: Body, wasMac = true): boolean {
	if (b.hardware && typeof b.hardware === 'object') return false;
	if ('mac' in b) return true;
	return wasMac;
}
