import { get } from 'svelte/store';
import { beforeEach, expect, it, vi } from 'vitest';
import { batch, clear, move, queue, remove, replace } from './batch';
import { forgetSecrets, forSending, heldRefs, secretLost } from './secrets';
import { api } from '../api/client';
import { installAuthGuard, logout, sessionExpired } from './session';

const SECRET = 'ZXhhbXBsZS1vbmx5';
const key = (name = 'k1', secret: string = SECRET) => ({ method: 'POST', path: '/v1/keys', body: { name, algorithm: 'hmac-sha256', secret } }) as const;
const stored = () => Object.keys(localStorage).map((k) => localStorage.getItem(k) ?? '');

beforeEach(() => {
	localStorage.clear();
	clear();
	forgetSecrets();
});

it('a queued key create stores no secret anywhere in localStorage', () => {
	queue({ ...key() });
	expect(stored().some((v) => v.includes(SECRET))).toBe(false);
	const op = get(batch)[0];
	expect(op.secretRef).toMatch(/^[0-9a-f]{32}$/);
	expect((op.body as Record<string, unknown>).secret).toBeUndefined();
	expect(forSending(op).body).toMatchObject({ secret: SECRET });
});
it('a batch.set with a secret is still stripped before storage', () => {
	batch.set([{ ...key() }]);
	expect(stored().some((v) => v.includes(SECRET))).toBe(false);
});
it('removing, clearing and staging the step forgets its secret', () => {
	queue({ ...key() });
	expect(get(heldRefs).size).toBe(1);
	remove(0);
	expect(get(heldRefs).size).toBe(0);
	queue({ ...key() });
	clear();
	expect(get(heldRefs).size).toBe(0);
	queue({ ...key() });
	replace(0, { method: 'POST', path: '/v1/keys', body: { name: 'k1', algorithm: 'hmac-sha256' } });
	expect(get(heldRefs).size).toBe(0);
});
it('moving a step keeps its secret', () => {
	queue({ ...key('a') });
	queue({ method: 'POST', path: '/v1/x' });
	move(0, 1);
	expect(get(heldRefs).size).toBe(1);
	expect(forSending(get(batch)[1]).body).toMatchObject({ secret: SECRET });
});
it('editing the name of a key step keeps the secret; typing a new one replaces it', () => {
	queue({ ...key() });
	const first = get(batch)[0];
	replace(0, { ...first, body: { name: 'renamed', algorithm: 'hmac-sha256' } });
	expect(forSending(get(batch)[0]).body).toMatchObject({ name: 'renamed', secret: SECRET });
	replace(0, { ...key('renamed', 'bmV3LXNlY3JldA') });
	expect(get(heldRefs).size).toBe(1);
	expect(get(batch)[0].secretRef).not.toBe(first.secretRef);
	expect(forSending(get(batch)[0]).body).toMatchObject({ secret: 'bmV3LXNlY3JldA' });
});
it('a step from another tab is lost here', () => {
	const ref = 'a'.repeat(32);
	const op = { method: 'POST', path: '/v1/keys', body: { name: 'k' }, secretRef: ref };
	window.dispatchEvent(new StorageEvent('storage', { key: 'mooring-batch-v2', newValue: JSON.stringify([op]) }));
	expect(secretLost(get(batch)[0])).toBe(true);
});
it('a malformed secretRef from storage is dropped', () => {
	const op = { method: 'POST', path: '/v1/keys', body: { name: 'k' }, secretRef: 'nope' };
	window.dispatchEvent(new StorageEvent('storage', { key: 'mooring-batch-v2', newValue: JSON.stringify([op]) }));
	expect(get(batch)[0].secretRef).toBeUndefined();
});
it('logout, session-ended and a 401 on any API call forget the secrets', async () => {
	vi.stubGlobal('fetch', async (req: Request) => (req.method === 'DELETE' ? new Response(null, { status: 204 }) : new Response(null, { status: 401 })));
	queue({ ...key() });
	await logout();
	expect(get(heldRefs).size).toBe(0);
	queue({ ...key() });
	expect(get(heldRefs).size).toBe(1);
	sessionExpired.set(true);
	expect(get(heldRefs).size).toBe(0);
	sessionExpired.set(false);
	queue({ ...key() });
	installAuthGuard();
	await api.GET('/v1/draft');
	expect(get(heldRefs).size).toBe(0);
	vi.unstubAllGlobals();
});
