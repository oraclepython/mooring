import type { components } from './api/schema';

type Space = components['schemas']['OptionSpace'];
type Def = components['schemas']['OptionDefinition'];
type Body = Record<string, unknown>;

// Number inputs bind to number | null (or a string when typed oddly); empty means "not given".
type Num = number | string | null | undefined;
const given = (n: Num): boolean => n !== null && n !== undefined && String(n).trim() !== '';
const num = (n: Num): number => Number(n);

export type SpaceForm = { name: string; code_width: Num; length_width: Num; hash_size: Num };
export const spaceFormOf = (s: Space | null): SpaceForm => ({ name: s?.name ?? '', code_width: s?.code_width ?? null, length_width: s?.length_width ?? null, hash_size: s?.hash_size ?? null });

/** An empty number is omitted: the API defaults it. The API validates the ranges. */
export function spaceCreateBody(f: SpaceForm): Body {
	const b: Body = { name: f.name.trim() };
	for (const k of ['code_width', 'length_width', 'hash_size'] as const) if (given(f[k])) b[k] = num(f[k]);
	return b;
}
export function spacePatchBody(orig: Space, f: SpaceForm): Body {
	const b: Body = {};
	for (const k of ['code_width', 'length_width', 'hash_size'] as const) if (given(f[k]) && num(f[k]) !== orig[k]) b[k] = num(f[k]);
	return b;
}

export type DefForm = { space: string; name: string; code: Num; format: string };
export const defFormOf = (d: Def | null): DefForm => ({ space: d?.space ?? 'dhcp', name: d?.name ?? '', code: d?.code ?? null, format: d?.format ?? '' });
export function defCreateBody(f: DefForm): Body {
	const b: Body = { space: f.space, name: f.name.trim() };
	if (given(f.code)) b.code = num(f.code);
	if (f.format.trim()) b.format = f.format.trim();
	return b;
}
export function defPatchBody(orig: Def, f: DefForm): Body {
	const b: Body = {};
	if (given(f.code) && num(f.code) !== orig.code) b.code = num(f.code);
	if (f.format !== (orig.format ?? '')) b.format = f.format;
	return b;
}

const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const numOf = (v: unknown): number | null => (typeof v === 'number' ? v : null);

/** spaceFormOfBody is the inverse of spaceCreateBody/spacePatchBody, laid over base. */
export function spaceFormOfBody(b: Body, base: SpaceForm = spaceFormOf(null)): SpaceForm {
	const f = { ...base };
	if ('name' in b) f.name = str(b.name);
	for (const k of ['code_width', 'length_width', 'hash_size'] as const) if (k in b) f[k] = numOf(b[k]);
	return f;
}
/** defFormOfBody is the inverse of defCreateBody/defPatchBody, laid over base. */
export function defFormOfBody(b: Body, base: DefForm = defFormOf(null)): DefForm {
	const f = { ...base };
	if ('space' in b) f.space = str(b.space) || f.space;
	if ('name' in b) f.name = str(b.name);
	if ('code' in b) f.code = numOf(b.code);
	if ('format' in b) f.format = str(b.format);
	return f;
}
