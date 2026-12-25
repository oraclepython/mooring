import { get } from 'svelte/store';
import { beforeEach, expect, it, vi } from 'vitest';
import { connectDrift } from './drift';
import { startChangeSets, waiting } from './changesets';

class FakeES {
	static last: FakeES;
	onopen: (() => void) | null = null;
	onerror: (() => void) | null = null;
	readyState = 1;
	listeners: Record<string, ((e: { data: string }) => void)[]> = {};
	constructor() {
		FakeES.last = this;
	}
	addEventListener(n: string, f: (e: { data: string }) => void) {
		(this.listeners[n] ??= []).push(f);
	}
	close() {}
	emit(n: string, data: unknown) {
		for (const f of this.listeners[n] ?? []) f({ data: JSON.stringify(data) });
	}
}

const list = (...ids: string[]) => Response.json({ operations: ids.map((id) => ({ id, kind: id.startsWith('dep') ? 'deployment' : 'change-set' })), page: { total: ids.length, offset: 0, limit: 25 } });
let asked: string[] = [];
/** serve answers the reads of the open change sets in order; the last answer repeats. */
function serve(...answers: (() => Response | Promise<Response>)[]) {
	asked = [];
	vi.stubGlobal('fetch', async (req: Request) => {
		const u = new URL(req.url.replace('/api/v1/', '/v1/'), 'http://x');
		if (u.pathname !== '/v1/operations') return new Response(null, { status: 500 });
		asked.push(u.search);
		return answers[Math.min(asked.length, answers.length) - 1]();
	});
}
beforeEach(() => vi.unstubAllGlobals());

it('reads the change sets that need attention at the start, on the event and after a reconnect', async () => {
	serve(() => list('a'), () => list('a', 'b'), () => list());
	const close = connectDrift(() => new FakeES() as unknown as EventSource);
	const stop = startChangeSets();
	await vi.waitFor(() => expect(get(waiting)).toEqual({ total: 1, id: 'a', kind: 'change-set' }));
	expect(asked[0]).toBe('?status=needs_attention');
	FakeES.last.emit('operation', { id: 'b', kind: 'change-set', status: 'needs_attention', stage: 'staged' });
	await vi.waitFor(() => expect(get(waiting)).toEqual({ total: 2, id: 'a', kind: 'change-set' }));
	FakeES.last.onopen?.();
	await vi.waitFor(() => expect(get(waiting)).toEqual({ total: 0, id: '', kind: '' }));
	stop();
	close();
});

it('an older answer never replaces a newer one', async () => {
	let release: (r: Response) => void = () => {};
	serve(() => new Promise<Response>((r) => (release = r)), () => list('new'));
	const close = connectDrift(() => new FakeES() as unknown as EventSource);
	const stop = startChangeSets();
	await vi.waitFor(() => expect(asked).toHaveLength(1));
	FakeES.last.emit('operation', { id: 'new' });
	await vi.waitFor(() => expect(get(waiting).id).toBe('new'));
	release(list('old', 'older'));
	await new Promise((r) => setTimeout(r, 20));
	expect(get(waiting)).toEqual({ total: 1, id: 'new', kind: 'change-set' });
	stop();
	close();
});

it('stopping forgets what was waiting and stops reading', async () => {
	serve(() => list('a'));
	const close = connectDrift(() => new FakeES() as unknown as EventSource);
	const stop = startChangeSets();
	await vi.waitFor(() => expect(get(waiting).total).toBe(1));
	stop();
	expect(get(waiting)).toEqual({ total: 0, id: '', kind: '' });
	FakeES.last.emit('operation', { id: 'a' });
	FakeES.last.onopen?.();
	await new Promise((r) => setTimeout(r, 20));
	expect(asked).toHaveLength(1);
	close();
});

it('a deployment that waits comes first', async () => {
	serve(() => list('cs', 'dep'));
	const close = connectDrift(() => new FakeES() as unknown as EventSource);
	const stop = startChangeSets();
	await vi.waitFor(() => expect(get(waiting)).toEqual({ total: 2, id: 'dep', kind: 'deployment' }));
	stop();
	close();
});

it('the events of a normal deployment never empty or change what waits', async () => {
	serve(() => list('dep'));
	const close = connectDrift(() => new FakeES() as unknown as EventSource);
	const stop = startChangeSets();
	await vi.waitFor(() => expect(get(waiting).total).toBe(1));
	const seen: string[] = [];
	const off = waiting.subscribe((w) => seen.push(`${w.total} ${w.id}`));
	FakeES.last.emit('operation', { id: 'x', kind: 'deployment', status: 'running', stage: '' });
	FakeES.last.emit('operation', { id: 'x', kind: 'deployment', status: 'done', stage: '' });
	await vi.waitFor(() => expect(asked).toHaveLength(3));
	await new Promise((r) => setTimeout(r, 20));
	expect(new Set(seen)).toEqual(new Set(['1 dep']));
	off();
	stop();
	close();
});
