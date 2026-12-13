/** idPath is an entity id (`<kind>=<uuid>`) as a path segment: `=` and the lower-case hex and `-` are path-safe, so it is returned unchanged; anything else throws. */
export function idPath(id: string): string {
	if (!/^[a-z0-9-]+=[0-9a-f-]+$/.test(id)) throw new Error('not an entity id');
	return id;
}

/** entityRoute is the page of the entity with `id` (`<kind>=<uuid>`), or null when the id is malformed or its kind has no page of its own. */
export function entityRoute(id: string | null | undefined): string | null {
	if (!id || !/^[a-z0-9-]+=[0-9a-f-]+$/.test(id)) return null;
	const kind = id.slice(0, id.indexOf('='));
	switch (kind) {
		case 'host': return `/network/reservations/${id}/general`;
		case 'subnet': return `/network/subnets/${id}/general`;
		case 'pool': return `/network/pools/${id}/general`;
		case 'key': return `/config/keys/${id}/general`;
		case 'zone': return `/config/zones/${id}/general`;
		case 'option-def': return `/config/option-defs/${id}/general`;
		case 'option-space': return `/config/option-spaces/${id}/general`;
		case 'group': return `/config/groups/${id}/general`;
		case 'class': return `/config/classes/${id}/general`;
		case 'subclass': return `/config/subclasses/${id}/general`;
		case 'failover-peer': return `/config/failover-peers/${id}/general`;
		case 'shared-network': return `/network/shared-networks/${id}/general`;
		default: return null;
	}
}
