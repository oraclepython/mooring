/**
 * subnetKey mirrors model.SubnetKey (internal/conf/model/parent.go:12): the
 * Subnet answer carries `network` in CIDR form ("10.5.0.0/24") and `netmask`
 * only for a mask CIDR cannot express; the key is "<network>_<prefix>" or
 * "<network>_<netmask>".
 */
export function subnetKey(s: { network: string; netmask?: string | null }): string {
	if (s.netmask) return `${s.network.split('/')[0]}_${s.netmask}`;
	return s.network.replace('/', '_');
}

/** Paths use each key as one encoded segment. Pool keys (low-high, internal/api/pools.go:32) come from the API, never computed here. */
export const subnetPath = (key: string): string => `/v1/subnets/${encodeURIComponent(key)}`;
export const poolPath = (subnet: string, pool: string): string => `${subnetPath(subnet)}/pools/${encodeURIComponent(pool)}`;

/** idPath is an entity id (`<kind>=<uuid>`) as a path segment: `=` and the lower-case hex and `-` are path-safe, so it is returned unchanged; anything else throws. */
export function idPath(id: string): string {
	if (!/^[a-z0-9-]+=[0-9a-f-]+$/.test(id)) throw new Error('not an entity id');
	return id;
}
