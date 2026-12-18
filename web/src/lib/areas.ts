export type Tab = { label: string; href: string };
export type Area = { key: string; label: string; icon: string; tabs: Tab[]; extra?: string[]; bottom?: boolean };

export const AREAS: Area[] = [
	{ key: 'overview', label: 'Overview', icon: '⌂', tabs: [] },
	{
		key: 'network',
		label: 'Network',
		icon: '⇄',
		tabs: [
			{ label: 'Subnets', href: '/network/subnets' },
			{ label: 'Pools', href: '/network/pools' },
			{ label: 'Reservations', href: '/network/reservations' },
			{ label: 'Leases', href: '/network/leases' },
			{ label: 'Shared networks', href: '/network/shared-networks' }
		],
		extra: ['/subnets', '/pools', '/reservations']
	},
	{
		key: 'config',
		label: 'DHCP config',
		icon: '☰',
		tabs: [
			{ label: 'Global', href: '/config/global' },
			{ label: 'Classes', href: '/config/classes' },
			{ label: 'Groups', href: '/config/groups' },
			{ label: 'Option definitions', href: '/config/option-defs' },
			{ label: 'Keys', href: '/config/keys' },
			{ label: 'Zones', href: '/config/zones' },
			{ label: 'Failover peers', href: '/config/failover-peers' },
			{ label: 'Comments', href: '/comments' }
		],
		extra: ['/global', '/config/subclasses', '/config/option-spaces', '/keys', '/zones', '/option-defs']
	},
	{
		key: 'operations',
		label: 'Operations',
		icon: '▶',
		tabs: [
			{ label: 'Draft', href: '/draft/diff' },
			{ label: 'Batch', href: '/batch' },
			{ label: 'Deploy', href: '/deploy' },
			{ label: 'Deployments', href: '/deployments' },
			{ label: 'Revisions', href: '/operations/revisions' },
			{ label: 'Drift', href: '/drift' }
		],
		extra: ['/draft']
	},
	{
		key: 'monitoring',
		label: 'Monitoring',
		icon: '◉',
		tabs: [
			{ label: 'Live log', href: '/monitoring/log' },
			{ label: 'DHCP events', href: '/events' },
			{ label: 'DNS', href: '/dns' },
			{ label: 'Lifecycle', href: '/lifecycle' },
			{ label: 'History', href: '/history' },
			{ label: 'Notifications', href: '/notifications' }
		]
	},
	// /lifecycle highlights Monitoring; this link only opens it (17a).
	{ key: 'settings', label: 'Settings', icon: '⚙', tabs: [
			{ label: 'DHCP server', href: '/settings/dhcp' },
			{ label: 'Mooring', href: '/settings/mooring' },
			{ label: 'Host lifecycle', href: '/lifecycle' },
			{ label: 'Account', href: '/settings/account' }
		],
		bottom: true }
];

const under = (path: string, prefix: string) => path === prefix || path.startsWith(prefix + '/');

/** matchLen: length of the longest prefix of this area's tabs/extra that path falls under (0 = none). */
function matchLen(a: Area, path: string): number {
	if (a.key === 'settings') return under(path, '/settings') ? '/settings'.length : 0;
	let best = 0;
	for (const p of [...a.tabs.map((t) => t.href), ...(a.extra ?? [])]) if (under(path, p)) best = Math.max(best, p.length);
	return best;
}

/** areaOf names the area a path belongs to; '/' and unknown paths are the overview. */
export function areaOf(pathname: string): string {
	let key = 'overview';
	let best = 0;
	for (const a of AREAS) {
		const n = matchLen(a, pathname);
		if (n > best) {
			best = n;
			key = a.key;
		}
	}
	return key;
}

/** activeTab: href of the tab of area that matches path longest ('' if none). Draft sub-pages count for the Draft tab. */
export function activeTab(a: Area, path: string): string {
	let best = '';
	for (const t of a.tabs) {
		const prefix = t.href === '/draft/diff' ? '/draft' : t.href;
		if (under(path, prefix) && prefix.length >= best.length) best = t.href;
	}
	if (best === '' && a.key === 'config' && under(path, '/global')) best = '/config/global';
	if (best === '' && a.key === 'config' && under(path, '/config/subclasses')) best = '/config/classes';
	if (best === '' && a.key === 'config' && under(path, '/config/option-spaces')) best = '/config/option-defs';
	if (best === '' && a.key === 'network') {
		const m = ['/subnets', '/pools', '/reservations'].find((p) => under(path, p));
		if (m) best = '/network' + m;
	}
	return best;
}
