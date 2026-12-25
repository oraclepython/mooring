import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { tick } from 'svelte';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$app/state', async () => await import('./testing-page.svelte'));
import { goto } from '$app/navigation';
import { page as pg } from './testing-page.svelte';
import { noRead } from './api/client';
import type { ListQuery } from './listquery';
import type { PageAnswer, pagedList } from './paged.svelte';
import Harness from './components/PagedHarness.svelte';

type Row = { id: string; at: number };
type Options = Parameters<typeof pagedList<Row>>[0];
type List = ReturnType<typeof pagedList<Row>>;

const row = (at: number): Row => ({ id: 'r' + at, at });
const answer = (ats: number[], total = ats.length): PageAnswer<Row> => ({ rows: ats.map(row), total, problem: null });
const live = { id: (r: Row) => r.id, newer: (a: Row, b: Row) => b.at - a.at };
const ids = (l: List) => l.rows.map((r) => r.id);
const settle = async () => {
	for (let i = 0; i < 5; i++) await tick();
};

beforeEach(() => {
	pg.url = new URL('http://x/list');
	vi.mocked(goto).mockReset();
	vi.mocked(goto).mockImplementation(async (to) => {
		pg.url = new URL(String(to), pg.url);
	});
});
afterEach(cleanup);

function mount(o: Partial<Options> & Pick<Options, 'load'>): List {
	let list!: List;
	render(Harness, { options: { names: () => ['q'], ...o }, onready: (l: List) => (list = l) });
	return list;
}
/** held is a load whose answers are given by the test, in any order. */
function held() {
	const asked: { q: ListQuery; give: (a: PageAnswer<Row>) => void; fail: () => void }[] = [];
	const load = (q: ListQuery) =>
		new Promise<PageAnswer<Row>>((give, reject) => asked.push({ q, give, fail: () => reject(new TypeError('network')) }));
	return { asked, load };
}

it('a page past the end goes to the last page, never to an empty table', async () => {
	pg.url = new URL('http://x/list?offset=100&limit=10');
	const list = mount({ load: async (q) => answer(q.offset < 30 ? [1] : [], 30) });
	await settle();
	expect(goto).toHaveBeenCalledWith('/list?offset=20&limit=10', { reset: false, replaceState: true }); // Back must not land past the end again
	expect(list.query.offset).toBe(20);
	expect(ids(list)).toEqual(['r1']);
});

it('going back restores the page, the filters and the filter inputs', async () => {
	const asked: ListQuery[] = [];
	pg.url = new URL('http://x/list?q=abc&offset=25');
	const list = mount({ load: async (q) => (asked.push(q), answer([q.offset], 100)) });
	await settle();
	const before = pg.url;
	list.go({ q: 'zz' }, 0, 25);
	await settle();
	expect(screen.getByRole('textbox')).toHaveValue('zz');
	pg.url = before;
	await settle();
	expect(screen.getByRole('textbox')).toHaveValue('abc');
	expect(asked.at(-1)).toEqual({ filters: { q: 'abc' }, offset: 25, limit: 25 });
	expect(ids(list)).toEqual(['r25']);
});

it('a row that arrives while page 1 is read is neither lost nor shown twice', async () => {
	const { asked, load } = held();
	const list = mount({ load, live });
	list.arrived(row(5));
	list.arrived(row(4));
	expect(list.rows).toEqual([]);
	asked[0].give(answer([4, 3]));
	await settle();
	expect(ids(list)).toEqual(['r5', 'r4', 'r3']);
	expect(list.total).toBe(3);
});

it('a row that arrives while a later page is read is counted once, and not if the page holds it', async () => {
	pg.url = new URL('http://x/list?offset=25');
	const { asked, load } = held();
	const list = mount({ load, live });
	list.arrived(row(90));
	list.arrived(row(90));
	list.arrived(row(4));
	asked[0].give(answer([4, 3], 40));
	await settle();
	expect(list.fresh).toBe(1);
	expect(ids(list)).toEqual(['r4', 'r3']);
	expect(list.total).toBe(40);
});

it('a filter applied on page 3 starts at page 1', async () => {
	pg.url = new URL('http://x/list?offset=50');
	const list = mount({ load: async () => answer([1], 100) });
	await settle();
	await fireEvent.input(screen.getByRole('textbox'), { target: { value: 'pc' } });
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	await settle();
	expect(goto).toHaveBeenLastCalledWith('/list?q=pc', { reset: false });
	expect(list.query).toEqual({ filters: { q: 'pc' }, offset: 0, limit: 25 });
});

it('page and size move within the filters; go keeps the named parameters and can replace', async () => {
	pg.url = new URL('http://x/list?q=a&from=offset%3D25&junk=1');
	const list = mount({ load: async () => answer([1], 100), keep: ['from'] });
	await settle();
	list.page(25);
	expect(goto).toHaveBeenLastCalledWith('/list?from=offset%3D25&q=a&offset=25', { reset: false });
	await settle();
	list.size(50);
	expect(goto).toHaveBeenLastCalledWith('/list?from=offset%3D25&q=a&limit=50', { reset: false });
	await settle();
	list.go({}, 0, 25, true);
	expect(goto).toHaveBeenLastCalledWith('/list?from=offset%3D25', { reset: false, replaceState: true });
});

it('on page 1 a new row goes in by the order, the page stays at its size, the total grows', async () => {
	pg.url = new URL('http://x/list?limit=3');
	const list = mount({ load: async () => answer([8, 6, 4], 10), live });
	await settle();
	list.arrived(row(7));
	expect(ids(list)).toEqual(['r8', 'r7', 'r6']);
	expect(list.total).toBe(11);
	list.arrived(row(9));
	list.arrived(row(9));
	list.arrived(row(4)); // known, though cut off the page
	expect(ids(list)).toEqual(['r9', 'r8', 'r7']);
	expect(list.total).toBe(12);
	expect(list.fresh).toBe(0);
});

it('the total never passes max', async () => {
	const list = mount({ load: async () => answer([1], 999), live: { ...live, max: 1000 } });
	await settle();
	list.arrived(row(2));
	list.arrived(row(3));
	expect(list.total).toBe(1000);
});

it('on a later page the rows stand still, "N new" counts and leads to page 1', async () => {
	pg.url = new URL('http://x/list?offset=25');
	const list = mount({ load: async (q) => answer(q.offset ? [2] : [9, 8], 30), live });
	await settle();
	expect(screen.queryByRole('status')).toBeNull();
	list.arrived(row(8));
	list.arrived(row(9));
	list.arrived(row(9));
	list.arrived(row(2)); // on the page
	await settle();
	expect(ids(list)).toEqual(['r2']);
	expect(list.total).toBe(30);
	expect(screen.getByRole('status')).toHaveTextContent('2 new');
	await fireEvent.click(screen.getByRole('button', { name: 'Go to the newest' }));
	await settle();
	expect(list.query.offset).toBe(0);
	expect(ids(list)).toEqual(['r9', 'r8']);
	expect(screen.queryByRole('status')).toBeNull();
});

it('resync on page 1 reads it again; on a later page it only counts', async () => {
	const asked: ListQuery[] = [];
	let total = 30;
	const list = mount({ load: async (q) => (asked.push(q), answer([q.offset + 1], total)), live });
	await settle();
	list.resync();
	await settle();
	expect(asked).toHaveLength(2);
	expect(asked[1]).toEqual(asked[0]);

	list.go({ q: 'a' }, 25, 25);
	await settle();
	total = 34;
	list.resync();
	await settle();
	expect(asked.at(-1)).toEqual({ filters: { q: 'a' }, offset: 0, limit: 1 });
	expect(list.fresh).toBe(4);
	expect(list.total).toBe(30);
	expect(ids(list)).toEqual(['r26']);
	total = 20;
	list.resync();
	await settle();
	expect(list.fresh).toBe(4); // never lower
});

it('a recount never lowers "N new": the total stands at its cap while rows arrive', async () => {
	pg.url = new URL('http://x/list?offset=25');
	const list = mount({ load: async () => answer([1], 1000), live: { ...live, max: 1000 } });
	await settle();
	list.arrived(row(2));
	list.arrived(row(3));
	list.arrived(row(4));
	list.resync();
	await settle();
	expect(list.fresh).toBe(3);
});

it('Apply with the filters already shown reads the list again, the address unchanged', async () => {
	// not written as writeQuery would: order, offset=0, the default limit and an unknown parameter
	pg.url = new URL('http://x/list?limit=25&offset=0&q=pc&junk=1&from=offset%3D25');
	const asked: ListQuery[] = [];
	const list = mount({ load: async (q) => (asked.push(q), answer([asked.length])), keep: ['from'] });
	await settle();
	await fireEvent.click(screen.getByRole('button', { name: 'Apply' }));
	await settle();
	expect(goto).not.toHaveBeenCalled();
	expect(asked).toHaveLength(2);
	expect(ids(list)).toEqual(['r2']);
});

it('a count that answers after another page was read is dropped', async () => {
	pg.url = new URL('http://x/list?offset=25');
	const { asked, load } = held();
	const list = mount({ load, live });
	asked[0].give(answer([1], 30));
	await settle();
	list.resync();
	list.page(50);
	await settle();
	asked[2].give(answer([2], 60));
	await settle();
	asked[1].give(answer([9], 90));
	await settle();
	expect(list.fresh).toBe(0);
});

it('an answer to an older request never replaces a newer one', async () => {
	const { asked, load } = held();
	const list = mount({ load });
	list.page(25);
	await settle();
	asked[1].give(answer([2], 50));
	await settle();
	asked[0].give(answer([1], 50));
	await settle();
	expect(ids(list)).toEqual(['r2']);
	expect(list.read).toBe(true);
});

it('a failed read keeps the rows, shows the problem and loses no arrival', async () => {
	const { asked, load } = held();
	const list = mount({ load, live });
	expect(list.read).toBe(false);
	asked[0].give(answer([1]));
	await settle();
	list.reload();
	await settle();
	list.arrived(row(2));
	asked[1].fail();
	await settle();
	expect(ids(list)).toEqual(['r2', 'r1']);
	expect(list.problem).toEqual(noRead);
	expect(screen.getByText(noRead.title!)).toBeInTheDocument();
	list.reload();
	await settle();
	asked[2].give({ rows: [], total: 0, problem: { status: 500, title: 'boom' } });
	await settle();
	expect(ids(list)).toEqual(['r2', 'r1']);
	expect(list.problem?.title).toBe('boom');
});

it('update changes the rows shown', async () => {
	const list = mount({ load: async () => answer([2, 1]) });
	await settle();
	list.update((rows) => rows.filter((r) => r.id !== 'r2'));
	expect(ids(list)).toEqual(['r1']);
});
