import { api } from './api/client';

/** subnetOptions loads the subnet filter options: value the subnet id, label its network. */
export async function subnetOptions(): Promise<{ value: string; label: string }[]> {
	const { data } = await api.GET('/v1/subnets');
	return (data?.subnets ?? []).map((s) => ({ value: s.id ?? '', label: s.network ?? '' }));
}
