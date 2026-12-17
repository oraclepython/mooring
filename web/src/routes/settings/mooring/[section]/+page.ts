import { redirect } from '@sveltejs/kit';

const SECTIONS = ['interface', 'sessions', 'drift-deploy', 'lifecycle-dns', 'retention', 'host'];

// Any other section name opens Interface.
export function load({ params }: { params: { section: string } }) {
	if (!SECTIONS.includes(params.section)) redirect(307, '/settings/mooring/interface');
}
