import { api } from './client';

/** draftEtag reads the current draft ETag (the If-Match for writes); null when it cannot be read. */
export async function draftEtag(): Promise<string | null> {
	try {
		const { response } = await api.GET('/v1/draft');
		return response.headers.get('ETag');
	} catch {
		return null;
	}
}
