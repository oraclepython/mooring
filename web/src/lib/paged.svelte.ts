// The page logic of a list: the window and the filters kept in the address (or
// read from it), one read per change of them, and optionally rows that arrive
// while the list is shown.
import { untrack } from 'svelte';
import { fromStore } from 'svelte/store';
import { goto } from '$app/navigation';
import { page as at } from '$app/state';
import { noRead, type Problem } from './api/client';
import { readQuery, writeQuery, type ListQuery } from './listquery';
import { mooring } from './stores/mooring';

export type PageAnswer<T> = { rows: T[]; total: number; problem: Problem | null };
type Address = Parameters<typeof readQuery>[0];

/** pagedList is called while a component is set up. What load reads before its first await makes the list load again. */
export function pagedList<T>(o: {
	/** the filters kept in the address */
	names: () => string[];
	/** other parameters of the address to leave alone */
	keep?: string[];
	load: (q: ListQuery) => Promise<PageAnswer<T>>;
	/** rows may arrive: newer is the sort order, newest first; max caps the total */
	live?: { id: (row: T) => string; newer: (a: T, b: T) => number; max?: number };
}) {
	const settings = fromStore(mooring);
	const pageSize = $derived(settings.current?.settings.page_size ?? 25); // a primitive: another setting changing does not reload the list
	const query = $derived(readQuery(at.url, o.names(), pageSize));

	let rows = $state<T[]>([]);
	let total = $state(0);
	let problem = $state<Problem | null>(null);
	let read = $state(false);
	let fresh = $state(0);
	let again = $state(0);

	// Only the answer to the latest query is shown: an older, slower answer
	// arriving after a newer one is dropped.
	let seq = 0;
	let counts = 0;
	let reading = false;
	let held: T[] = []; // arrived while reading
	let seen = new Set<string>(); // ids read or arrived since the last read

	const ask = (q: ListQuery) => o.load(q).catch((): PageAnswer<T> => ({ rows: [], total: 0, problem: noRead }));

	function take(row: T) {
		const live = o.live!;
		const id = live.id(row);
		if (seen.has(id)) return;
		seen.add(id);
		if (query.offset > 0) {
			fresh++;
			return;
		}
		const i = rows.findIndex((r) => live.newer(row, r) <= 0);
		const next = [...rows];
		next.splice(i < 0 ? next.length : i, 0, row);
		rows = next.slice(0, query.limit);
		total = Math.min(total + 1, live.max ?? Infinity);
	}

	$effect(() => {
		const q = query;
		void again;
		const mine = ++seq;
		reading = true;
		held = []; // what arrived before this request is in its answer
		void (async () => {
			const a = await ask(q);
			if (mine !== seq) return;
			problem = a.problem;
			read = true;
			if (!a.problem && a.total > 0 && q.offset >= a.total) {
				go(q.filters, Math.floor((a.total - 1) / q.limit) * q.limit, q.limit, true); // Back must not land past the end again
				return;
			}
			reading = false;
			if (!a.problem) {
				rows = a.rows;
				total = a.total;
				fresh = 0;
				seen = new Set(o.live ? a.rows.map(o.live.id) : []);
			}
			held.forEach(take);
			held = [];
		})();
	});

	/** the query string go writes for this window, the other parameters taken from url */
	function write(url: Address, filters: Record<string, string>, offset: number, limit: number) {
		const kept: Record<string, string> = {};
		for (const k of o.keep ?? []) {
			const v = url.searchParams.get(k);
			if (v) kept[k] = v;
		}
		return writeQuery({ ...kept, ...filters }, offset, limit, pageSize);
	}

	/** what write gives for an address read back, so two ways of writing one query compare equal */
	function same(url: Address) {
		const q = readQuery(url, o.names(), pageSize);
		return write(url, q.filters, q.offset, q.limit);
	}

	function go(filters: Record<string, string>, offset: number, limit: number, replace = false) {
		const to = at.url.pathname + write(at.url, filters, offset, limit);
		// Apply with nothing changed reads the list again, without a second history entry for one address
		if (same(new URL(to, at.url.href)) === same(at.url)) return reload();
		void goto(to, { reset: false, ...(replace && { replaceState: true }) });
	}

	const reload = () => untrack(() => void again++);

	return {
		get query() {
			return query;
		},
		get rows() {
			return rows;
		},
		get total() {
			return total;
		},
		get problem() {
			return problem;
		},
		/** one answer has arrived */
		get read() {
			return read;
		},
		/** new rows not shown, on a later page */
		get fresh() {
			return fresh;
		},
		go,
		page: (offset: number) => go(query.filters, offset, query.limit),
		size: (limit: number) => go(query.filters, 0, limit),
		/** reads the page shown again */
		reload,
		update: (f: (rows: T[]) => T[]) => untrack(() => void (rows = f(rows))),
		arrived: (row: T) =>
			untrack(() => {
				if (!o.live) return;
				if (reading) held.push(row);
				else take(row);
			}),
		/** for when rows may have been missed: page 1 is read again, a later page only counts */
		resync: () =>
			untrack(() => {
				if (query.offset === 0 || reading) return reload();
				const mine = seq;
				const count = ++counts;
				void ask({ filters: query.filters, offset: 0, limit: 1 }).then((a) => {
					if (mine !== seq || count !== counts) return;
					if (a.problem) problem = a.problem;
					else fresh = Math.max(fresh, a.total - total); // never lower: at the cap, rows already counted add nothing to the total
				});
			})
	};
}
