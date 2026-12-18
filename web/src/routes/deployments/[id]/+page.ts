import { redirect } from '@sveltejs/kit';

// Moved under its area (leg 17e); old links keep their query.
export function load({ params, url }: { params: { id: string }; url: URL }) {
	redirect(307, '/operations/deployments/' + params.id + url.search);
}
