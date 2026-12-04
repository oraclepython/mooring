import type { components } from './api/schema';

type Key = components['schemas']['Key'];
type Zone = components['schemas']['Zone'];
type Body = Record<string, unknown>;

/** The algorithms the API accepts (generated type; display only, the API validates). */
export const ALGORITHMS: NonNullable<Key['algorithm']>[] = ['hmac-md5', 'hmac-sha1', 'hmac-sha224', 'hmac-sha256', 'hmac-sha384', 'hmac-sha512'];

export type KeyForm = { name: string; algorithm: string; secret: string };
/** The secret is write-only: the form never starts with one. */
export const keyFormOf = (k: Key | null): KeyForm => ({ name: k?.name ?? '', algorithm: k?.algorithm ?? 'hmac-sha256', secret: '' });

export function keyCreateBody(f: KeyForm): Body {
	const b: Body = { name: f.name.trim(), algorithm: f.algorithm };
	if (f.secret) b.secret = f.secret;
	return b;
}
/** keyPatchBody omits the secret unless one was typed (the API keeps the stored one); a changed name renames the key. */
export function keyPatchBody(orig: Key, f: KeyForm): Body {
	const b: Body = {};
	if (f.name.trim() !== orig.name) b.name = f.name.trim();
	if (f.algorithm !== orig.algorithm) b.algorithm = f.algorithm;
	if (f.secret) b.secret = f.secret;
	return b;
}

export type ZoneForm = { name: string; primary: string; secondary: string; key: string };
export const zoneFormOf = (z: Zone | null): ZoneForm => ({ name: z?.name ?? '', primary: (z?.primary ?? []).join(', '), secondary: (z?.secondary ?? []).join(', '), key: z?.key ?? '' });
export const splitList = (s: string): string[] => s.split(/[\s,]+/).filter(Boolean);

export function zoneCreateBody(f: ZoneForm): Body {
	const b: Body = { name: f.name.trim() };
	const p = splitList(f.primary);
	if (p.length) b.primary = p;
	const s = splitList(f.secondary);
	if (s.length) b.secondary = s;
	if (f.key) b.key = f.key;
	return b;
}
export function zonePatchBody(orig: Zone, f: ZoneForm): Body {
	const b: Body = {};
	const p = splitList(f.primary);
	if (p.join(',') !== (orig.primary ?? []).join(',')) b.primary = p;
	const s = splitList(f.secondary);
	if (s.join(',') !== (orig.secondary ?? []).join(',')) b.secondary = s;
	if (f.key !== (orig.key ?? '')) b.key = f.key || null;
	return b;
}

const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const strs = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : []);

/** keyFormOfBody is the inverse of keyCreateBody/keyPatchBody, laid over base. A queued body never holds a secret. */
export function keyFormOfBody(b: Body, base: KeyForm = keyFormOf(null)): KeyForm {
	const f = { ...base, secret: '' };
	if ('name' in b) f.name = str(b.name);
	if ('algorithm' in b) f.algorithm = str(b.algorithm) || f.algorithm;
	return f;
}
/** zoneFormOfBody is the inverse of zoneCreateBody/zonePatchBody, laid over base. */
export function zoneFormOfBody(b: Body, base: ZoneForm = zoneFormOf(null)): ZoneForm {
	const f = { ...base };
	if ('name' in b) f.name = str(b.name);
	if ('primary' in b) f.primary = strs(b.primary).join(', ');
	if ('secondary' in b) f.secondary = strs(b.secondary).join(', ');
	if ('key' in b) f.key = str(b.key);
	return f;
}
