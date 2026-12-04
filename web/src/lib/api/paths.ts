/** idPath is an entity id (`<kind>=<uuid>`) as a path segment: `=` and the lower-case hex and `-` are path-safe, so it is returned unchanged; anything else throws. */
export function idPath(id: string): string {
	if (!/^[a-z0-9-]+=[0-9a-f-]+$/.test(id)) throw new Error('not an entity id');
	return id;
}
