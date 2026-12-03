import type { components } from './api/schema';

type Reservation = components['schemas']['Reservation'];

/** ResForm is what the reservation form edits: plain strings, as typed. */
export type ResForm = { name: string; mac: string; hwType: string; hwAddress: string; clientId: string; fixed: string; parent: string };

/** The form shows MAC for ethernet or no hardware; another type shows type + address. */
export const macMode = (r: Reservation | null): boolean => !r?.hardware || r.hardware.type === 'ethernet';

export function formOf(r: Reservation | null): ResForm {
	return {
		name: r?.name ?? '',
		mac: r?.mac ?? '',
		hwType: r?.hardware?.type ?? 'ethernet',
		hwAddress: r?.hardware?.address ?? '',
		clientId: r?.client_id ?? '',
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
	const fx = splitAddresses(f.fixed);
	if (fx.join(',') !== (orig.fixed_addresses ?? []).join(',')) b.fixed_addresses = fx;
	if (f.parent.trim() && f.parent.trim() !== was.parent) b.parent = f.parent.trim();
	return b;
}
