import { api } from '../api/client';
import type { components } from '../api/schema';

export type ValueType = components['schemas']['ValueType'];
export type CatalogueParameter = Required<components['schemas']['CatalogueParameter']>;
export type CatalogueOption = Required<components['schemas']['CatalogueOption']>;
export type Scope = 'global' | 'shared-network' | 'subnet' | 'pool' | 'group' | 'host' | 'class' | 'subclass';

const cache = new Map<Scope, Promise<CatalogueParameter[]>>();

/** resetCatalogue empties the parameter cache (tests). */
export const resetCatalogue = (): void => cache.clear();

/** parameters lists dhcpd's statements valid in a scope; cached per scope, and a failed request is retried by the next call. */
export function parameters(scope: Scope): Promise<CatalogueParameter[]> {
	let p = cache.get(scope);
	if (!p) {
		p = (async () => {
			const r = await api.GET('/v1/catalogue/parameters', { params: { query: { scope } } });
			if (!r.data) throw new Error(`catalogue parameters: ${r.response.status}`);
			return (r.data.parameters ?? []) as CatalogueParameter[];
		})();
		cache.set(scope, p);
		p.catch(() => {
			if (cache.get(scope) === p) cache.delete(scope);
		});
	}
	return p;
}

/** options lists the known option definitions for a scope; not cached, definitions change with the draft. */
export async function options(scope: Scope): Promise<CatalogueOption[]> {
	const r = await api.GET('/v1/catalogue/options', { params: { query: { scope } } });
	if (!r.data) throw new Error(`catalogue options: ${r.response.status}`);
	return (r.data.options ?? []) as CatalogueOption[];
}

export const optionFull = (o: Pick<CatalogueOption, 'space' | 'name'>): string => (o.space === 'dhcp' ? o.name : o.space + '.' + o.name);
